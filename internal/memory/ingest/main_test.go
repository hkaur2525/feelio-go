package ingest

import (
	"os"
	"testing"

	"github.com/hkaur2525/feelio/internal/testdb"
)

// Stops the embedded PostgreSQL that integration tests may start (see testdb.Run).
func TestMain(m *testing.M) { os.Exit(testdb.Run(m)) }
