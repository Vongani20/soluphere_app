package database

import (
	"database/sql"
	"fmt"
	"log"
	"os"

	_ "github.com/go-sql-driver/mysql"
)

var DB *sql.DB

// InitDB initializes database using environment variables (backward compatibility)
func InitDB() {
	dbUser := os.Getenv("DB_USER")
	dbPassword := os.Getenv("DB_PASSWORD")
	dbHost := os.Getenv("DB_HOST")
	dbName := os.Getenv("DB_NAME")
	
	InitDBWithSecrets(dbUser, dbPassword, dbHost, dbName)
}

// InitDBWithSecrets initializes database with provided credentials
func InitDBWithSecrets(dbUser, dbPassword, dbHost, dbName string) {
	var err error

	// MySQL connection string format
	dsn := fmt.Sprintf("%s:%s@tcp(%s)/%s?parseTime=true&charset=utf8mb4&collation=utf8mb4_unicode_ci", 
		dbUser, dbPassword, dbHost, dbName)

	DB, err = sql.Open("mysql", dsn)
	if err != nil {
		log.Fatal("❌ Failed to connect to database:", err)
	}

	// Set connection pool settings
	DB.SetMaxOpenConns(25)
	DB.SetMaxIdleConns(25)
	DB.SetConnMaxLifetime(5 * 60) // 5 minutes

	err = DB.Ping()
	if err != nil {
		log.Fatal("❌ Failed to ping database:", err)
	}

	log.Println("✅ Connected to MySQL database successfully!")
	log.Printf("📊 Database: %s@%s/%s", dbUser, dbHost, dbName)
}

// GetDBConnectionString returns the MySQL connection string (useful for debugging)
func GetDBConnectionString(dbUser, dbPassword, dbHost, dbName string) string {
	return fmt.Sprintf("%s:%s@tcp(%s)/%s?parseTime=true", 
		dbUser, "********", dbHost, dbName) // Password masked for security
}