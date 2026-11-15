package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/joho/godotenv"
)

// loadDotEnv loads a .env file for local development. Real environment variables
// always win (godotenv.Load never overrides them), and nothing is loaded when
// APP_ENV=production, where configuration comes from the platform (Cloud Run
// secrets). It looks in the working directory and up to three parents, so it also
// works when started from cmd/server or an IDE.
//
// ENV_FILE overrides all of that: when set, exactly that file is loaded (also in
// production) and it must exist. Cloud Run mounts the feelio_secrets secret at
// /secrets/.env and sets ENV_FILE=/secrets/.env for both the service and the
// migration job.
func loadDotEnv() error {
	if path := os.Getenv("ENV_FILE"); path != "" {
		if err := godotenv.Load(path); err != nil {
			return fmt.Errorf("read ENV_FILE %s: %w", path, err)
		}
		fmt.Fprintln(os.Stderr, "loaded environment from", path)
		return nil
	}
	if os.Getenv("APP_ENV") == "production" {
		return nil
	}
	dir, err := os.Getwd()
	if err != nil {
		return nil
	}
	for i := 0; i < 4; i++ {
		path := filepath.Join(dir, ".env")
		if _, err := os.Stat(path); err == nil {
			if err := godotenv.Load(path); err != nil {
				return fmt.Errorf("read %s: %w (values containing spaces, # or quotes need double quotes)", path, err)
			}
			fmt.Fprintln(os.Stderr, "loaded environment from", path)
			return nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return nil
}
