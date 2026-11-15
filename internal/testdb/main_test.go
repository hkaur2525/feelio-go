package testdb

import (
	"os"
	"testing"
)

// Stops the embedded PostgreSQL that these tests start (see Run).
func TestMain(m *testing.M) { os.Exit(Run(m)) }
