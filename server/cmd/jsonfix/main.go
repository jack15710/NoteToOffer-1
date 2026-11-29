package main

import (
	"encoding/json"
	"fmt"
	"os"

	"pivotpath/server/internal/jsonout"
)

func main() {
	b, err := os.ReadFile(os.Args[1])
	if err != nil { panic(err) }
	m, rep, err := jsonout.Parse(string(b), nil)
	if err != nil { fmt.Fprintln(os.Stderr, "parse failed:", err); os.Exit(1) }
	fmt.Fprintf(os.Stderr, "level=%s note=%s repaired=%v\n", rep.Level, rep.Note, rep.Repaired)
	out, _ := json.MarshalIndent(m, "", "  ")
	if err := os.WriteFile(os.Args[2], out, 0o644); err != nil { panic(err) }
}
