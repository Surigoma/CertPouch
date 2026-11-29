package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/Surigoma/CertPouch/internal/config"
	"github.com/Surigoma/CertPouch/internal/storage"
)

func runPublicationStatus(args []string, stdout, stderr io.Writer, now time.Time) int {
	flags := flag.NewFlagSet("cert status", flag.ContinueOnError)
	flags.SetOutput(stderr)
	path := flags.String("config", "", "path to server YAML configuration")
	threshold := flags.Duration("expires-within", 30*24*time.Hour, "warn if a certificate expires within this duration")
	if code, ok := parseFlags(flags, args, stdout, stderr); !ok {
		return code
	}
	if *path == "" || *threshold < 0 || flags.NArg() != 0 {
		flags.Usage()
		return 2
	}
	directory, names, err := config.PublicationLocations(*path)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	slices.Sort(names)
	for i, name := range names {
		if !storage.ValidPublicationName(name) || (i > 0 && name == names[i-1]) {
			fmt.Fprintln(stderr, "invalid or duplicate configured certificate name")
			return 2
		}
	}
	code := 0
	report := make([]storage.PublicationStatus, 0, len(names))
	for _, name := range names {
		item := storage.InspectPublication(directory, name, now, *threshold)
		if item.State != "valid" {
			code = 1
		}
		report = append(report, item)
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(report); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return code
}
