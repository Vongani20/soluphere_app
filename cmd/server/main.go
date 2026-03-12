package main

import (
	"context"
	"log"
	"os"
	"solusphere_backend/database"
	"solusphere_backend/handlers"
	"solusphere_backend/internal/secrets"  // New import
	"solusphere_backend/middleware"
	"solusphere_backend/models"
	"solusphere_backend/services"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"
)

func main() {
	// Load .env first (fallback for local development)
	if err := godotenv.Load(); err != nil {
		log.Println("No .env file found, using environment variables")
	}

	// Initialize AWS Secrets Manager
	secretName := "solusphere/prod"
	region := "eu-west-1"
	
	log.Println("🔐 Initializing AWS Secrets Manager...")
	secretsManager, err := secrets.GetInstance(secretName, region)
	if err != nil {
		log.Fatalf("❌ Failed to initialize secrets manager: %v", err)
	}

	// Get secrets
	ctx := context.Background()
	appSecrets, err := secretsManager.GetSecrets(ctx)
	if err != nil {
		log.Fatalf("❌ Failed to retrieve secrets: %v", err)
	}
	log.Println("✅ Successfully retrieved secrets from AWS Secrets Manager")

	// Start background refresh of secrets
	secretsManager.StartRefreshTicker(ctx, 15*time.Minute)
	log.Println("🔄 Secret auto-refresh enabled (every 15 minutes)")

	// Set environment variables from secrets (for backward compatibility)
	os.Setenv("JWT_SECRET", appSecrets.JWTSecret)
	os.Setenv("GEMINI_API_KEY", appSecrets.GeminiAPIKey)
	os.Setenv("DB_USER", appSecrets.DBUser)
	os.Setenv("DB_PASSWORD", appSecrets.DBPassword)
	os.Setenv("DB_HOST", appSecrets.DBHost)
	os.Setenv("DB_NAME", appSecrets.DBName)
	os.Setenv("AWS_ACCESS_KEY_ID", appSecrets.AWSAccessKey)
	os.Setenv("AWS_SECRET_ACCESS_KEY", appSecrets.AWSSecretKey)
	os.Setenv("AWS_REGION", appSecrets.AWSRegion)
	os.Setenv("AWS_BUCKET_NAME", appSecrets.AWSBucketName)

	// Initialize MySQL database with secrets
	log.Println("📊 Connecting to MySQL database...")
	database.InitDBWithSecrets(
		appSecrets.DBUser,
		appSecrets.DBPassword,
		appSecrets.DBHost,
		appSecrets.DBName,
	)
	defer database.DB.Close()

	// Run database migrations
	if err := database.RunMigrations(database.DB); err != nil {
		log.Fatalf("❌ Failed to run migrations: %v", err)
	}
	log.Println("✅ Database migrations completed")

	// Initialize AWS services with secrets
	log.Println("☁️ Initializing AWS services...")
	if err := models.InitAWSWithSecrets(
		appSecrets.AWSAccessKey,
		appSecrets.AWSSecretKey,
		appSecrets.AWSRegion,
		appSecrets.AWSBucketName,
	); err != nil {
		log.Fatalf("❌ Failed to initialize AWS clients: %v", err)
	}
	log.Println("✅ AWS S3 and Rekognition clients initialized successfully")

	// Initialize services
	rekogSvc := services.NewRekognitionService()

	// Initialize Gemini chat service with secret
	log.Println("🤖 Initializing Gemini AI service...")
	services.InitGeminiWithKey(appSecrets.GeminiAPIKey)
	
	// Initialize Gemini Service for PDF processing
	geminiService, err := services.NewGeminiService(appSecrets.GeminiAPIKey)
	if err != nil {
		log.Printf("⚠️ Warning: Failed to initialize Gemini service: %v", err)
	} else {
		defer geminiService.Close()
		log.Println("✅ Gemini service initialized successfully")
	}

	// Initialize PDF Processor
	pdfProcessor := services.NewPDFProcessor(geminiService)

	// Initialize Upload Service
	uploadDir := os.Getenv("UPLOAD_DIR")
	if uploadDir == "" {
		uploadDir = "./uploads"
	}
	uploadService := services.NewUploadService(uploadDir)

	// Initialize BPO Analysis Handler
	bpoHandler := handlers.NewBPOAnalysisHandler(database.DB, pdfProcessor, uploadService)

	// Create Gin router
	r := gin.Default()

	// CORS configuration
	r.Use(cors.New(cors.Config{
		AllowOrigins:     []string{"http://localhost:5173", "http://localhost:3000", "http://localhost:2080"},
		AllowMethods:     []string{"GET", "POST", "PUT", "DELETE", "OPTIONS", "PATCH"},
		AllowHeaders:     []string{"Origin", "Authorization", "Content-Type", "X-Requested-With"},
		ExposeHeaders:    []string{"Content-Length"},
		AllowCredentials: true,
		MaxAge:           12 * time.Hour,
	}))

	// Add request logging middleware
	r.Use(func(c *gin.Context) {
		start := time.Now()
		c.Next()
		duration := time.Since(start)
		log.Printf("%s %s %d %v", c.Request.Method, c.Request.URL.Path, c.Writer.Status(), duration)
	})

	// Public routes
	public := r.Group("/api/auth")
	{
		public.POST("/register", handlers.Register)
		public.POST("/login", handlers.Login)
		public.POST("/face-login", handlers.FaceLogin(rekogSvc))
	}

	// Protected routes
	protected := r.Group("/api")
	protected.Use(middleware.AuthMiddleware())
	{
		// User routes
		protected.GET("/profile", handlers.Profile)

		// Helpdesk routes
		protected.POST("/helpdesk", handlers.SubmitTicketHandler)
		protected.POST("/helpdesk-chat", handlers.HelpdeskChatHandler)

		// Chatbot route
		protected.POST("/chatbot", handlers.ChatbotHandler(appSecrets.GeminiAPIKey))

		// BPO Analysis routes
		bpo := protected.Group("/bpo")
		{
			bpo.POST("/analyze-pdf", bpoHandler.UploadAndAnalyzePDF)
			bpo.GET("/analysis/:id", bpoHandler.GetAnalysisResult)
			bpo.GET("/analyses", bpoHandler.ListAnalyses)
			bpo.DELETE("/analysis/:id", bpoHandler.DeleteAnalysis)
		}

		// File upload routes
		protected.POST("/upload", handlers.UploadHandler)
	}

	// Health check
	r.GET("/health", func(c *gin.Context) {
		// Check database connection
		dbStatus := "healthy"
		if err := database.DB.Ping(); err != nil {
			dbStatus = "unhealthy"
		}

		c.JSON(200, gin.H{
			"message":       "Server is running",
			"timestamp":     time.Now().Format(time.RFC3339),
			"database":      dbStatus,
			"database_type": "MySQL",
			"aws_status":    "initialized",
			"secrets_from":  "aws-secrets-manager",
			"secret_name":   secretName,
			"port":          2080,
		})
	})

	// Start server - CHANGED TO PORT 2080
	port := os.Getenv("PORT")
	if port == "" {
		port = "2080"  // Changed from 8080 to 2080
	}

	log.Printf("🚀 Server starting on port %s", port)
	log.Printf("🌍 Environment: %s", gin.Mode())
	log.Printf("🔐 Using secrets from AWS Secrets Manager: %s", secretName)

	if err := r.Run(":" + port); err != nil {
		log.Fatalf("❌ Failed to start server: %v", err)
	}
}