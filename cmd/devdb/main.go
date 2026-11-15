// Command devdb runs a throwaway local PostgreSQL for development, so you can try
// Feelio without a Neon database. Data lives in .devdb/ (git-ignored) and survives restarts.
//
//	go run ./cmd/devdb          # prints a DATABASE_URL, Ctrl-C to stop
package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	embeddedpostgres "github.com/fergusstrange/embedded-postgres"
)

func main() {
	port := flag.Uint("port", 54329, "TCP port")
	dir := flag.String("dir", ".devdb", "data directory")
	flag.Parse()

	pg := embeddedpostgres.NewDatabase(embeddedpostgres.DefaultConfig().
		Port(uint32(*port)).
		DataPath(*dir + "/data").
		RuntimePath(*dir + "/run").
		BinariesPath(*dir + "/bin").
		Username("feelio").Password("feelio").Database("feelio").
		// Keep the database across restarts.
		RuntimePath(*dir + "/run"))
	if err := pg.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "start postgres:", err)
		os.Exit(1)
	}
	dsn := fmt.Sprintf("postgres://feelio:feelio@127.0.0.1:%d/feelio?sslmode=disable", *port)
	fmt.Println("PostgreSQL is running. Use:")
	fmt.Printf("  export DATABASE_URL=%q\n", dsn)
	fmt.Println("then: make migrate-up && make run     (Ctrl-C here to stop the database)")

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	if err := pg.Stop(); err != nil {
		fmt.Fprintln(os.Stderr, "stop postgres:", err)
		os.Exit(1)
	}
}
