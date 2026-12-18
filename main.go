// Package main is the entry point for the email validator service.
// It initializes and starts the HTTP server, sets up monitoring, and manages the service lifecycle.
package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"emailvalidator/internal/api"
	"emailvalidator/internal/service"
	"emailvalidator/pkg/cache"
)

func main() {
	// Validate authentication configuration before starting the service.
	auth, err := api.LoadBearerAuth()
	if err != nil {
		log.Fatalf("Invalid API authentication configuration: %v", err)
	}

	// Initialize Redis cache if REDIS_URL is provided
	var redisCache cache.Cache
	redisURL := os.Getenv("REDIS_URL")
	if redisURL != "" {
		var err error
		redisCache, err = cache.NewRedisCache(redisURL)
		if err != nil {
			log.Printf("Warning: Failed to connect to Redis at %s: %v. Using in-memory cache instead.", redisURL, err)
			redisCache = nil
		} else {
			log.Printf("Connected to Redis at %s", redisURL)
		}
	} else {
		log.Println("REDIS_URL not set, using in-memory cache")
	}

	// Create service instances
	emailService, err := service.NewEmailServiceWithCache(redisCache)
	if err != nil {
		if redisCache != nil {
			_ = redisCache.Close()
		}
		log.Fatalf("Failed to initialize email service: %v", err)
	}

	// Defer Redis cleanup after all fatal error checks
	if redisCache != nil {
		defer func() {
			if err := redisCache.Close(); err != nil {
				log.Printf("Warning: Failed to close Redis connection: %v", err)
			}
		}()
	}

	// Create and configure HTTP handler
	router := api.NewRouter(api.NewHandler(emailService), auth, ".")

	// Start server
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	log.Printf("Starting server on :%s", port)

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           router,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       120 * time.Second,
		ReadHeaderTimeout: 2 * time.Second,
	}

	if err := srv.ListenAndServe(); err != nil {
		log.Printf("Server failed: %v", err)
		// Exit with error code - defers will run before exit
	}
}
