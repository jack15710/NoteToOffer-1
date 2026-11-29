// Command h1bimport imports the USCIS H-1B Employer Data Hub CSV into the
// configured Postgres (Neon) database. It exists because some cloud egress
// paths cannot reach uscis.gov within the request timeout; run it locally:
//
//	go run ./cmd/h1bimport -csv /path/h1b_datahubexport-2023.csv -pg "$DATABASE_URL"
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"time"

	"pivotpath/server/internal/jobs"
	"pivotpath/server/internal/store"
)

func main() {
	csvPath := flag.String("csv", "", "local USCIS CSV path (optional; empty = download from -url)")
	pg := flag.String("pg", os.Getenv("DATABASE_URL"), "Postgres/Neon DSN")
	url := flag.String("url", jobs.H1BCSVURLDefault, "CSV URL when -csv is empty")
	flag.Parse()
	if *pg == "" {
		log.Fatal("-pg or DATABASE_URL is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	st, err := store.Open("/tmp/pivotpath-h1bimport", store.WithDriver("postgres"), store.WithDSN(*pg))
	if err != nil {
		log.Fatalf("open postgres: %v", err)
	}
	defer st.Close()
	svc := jobs.New(st.DB)
	target := *url
	var srv *httptest.Server
	if *csvPath != "" {
		raw, err := os.ReadFile(*csvPath)
		if err != nil {
			log.Fatalf("read csv: %v", err)
		}
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/csv")
			_, _ = w.Write(raw)
		}))
		defer srv.Close()
		target = srv.URL
	}
	rep, err := svc.IngestH1B(ctx, target)
	if err != nil {
		log.Fatalf("ingest h1b: %v", err)
	}
	out, _ := json.MarshalIndent(rep, "", "  ")
	fmt.Println(string(out))
}
