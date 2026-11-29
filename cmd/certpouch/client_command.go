package main

import (
	"flag"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Surigoma/CertPouch/internal/config"
	"github.com/Surigoma/CertPouch/internal/distribution"
	"github.com/Surigoma/CertPouch/internal/storage"
)

const clientCommandUsage = "Usage: certpouch configure client-command --config PATH --url HTTPS_ORIGIN [--id ID] [--name NAME] [--unit UNIT] [--action restart|reload] [--out DIR]"

// runClientCommand prints a configure client command that pins the CA bundle
// this server publishes at distribution.CAPath. It reads only public CA
// certificates and prints no credentials.
func runClientCommand(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("configure client-command", flag.ContinueOnError)
	flags.SetOutput(stderr)
	path := flags.String("config", "", "path to the server YAML configuration")
	origin := flags.String("url", "", "HTTPS origin that clients use to reach this server")
	id := flags.String("id", "", "client ID (printed as CLIENT_ID when omitted)")
	name := flags.String("name", "", "certificate name (printed as CERTIFICATE_NAME when omitted)")
	unit := flags.String("unit", "", "systemd unit on the client (printed as SERVICE_UNIT when omitted)")
	action := flags.String("action", "", "systemd operation on the client: restart or reload")
	out := flags.String("out", "/etc/certpouch", "absolute path to the new client configuration directory")
	if code, ok := parseFlags(flags, args, stdout, stderr); !ok {
		return code
	}
	// --out names a path on the client host, which may not share this OS.
	if *path == "" || *origin == "" || flags.NArg() != 0 || !(strings.HasPrefix(*out, "/") || filepath.IsAbs(*out)) {
		fmt.Fprintln(stderr, clientCommandUsage)
		return 2
	}
	u, err := url.Parse(*origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		(u.EscapedPath() != "" && u.EscapedPath() != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		fmt.Fprintln(stderr, "--url must be an HTTPS origin such as https://certs.example.internal:8443")
		return 2
	}
	if (*id != "" && !storage.ValidPublicationName(*id)) || (*name != "" && !storage.ValidPublicationName(*name)) ||
		(*unit != "" && !unitPattern.MatchString(*unit)) || (*action != "" && *action != "restart" && *action != "reload") {
		fmt.Fprintln(stderr, "invalid --id, --name, --unit, or --action")
		return 2
	}
	certificates, err := config.DistributionCA(*path)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	parts := []string{"certpouch", "configure", "client",
		"--out", *out, "--url", strings.TrimSuffix(*origin, "/"),
		"--id", orPlaceholder(*id, "CLIENT_ID"),
		"--name", orPlaceholder(*name, "CERTIFICATE_NAME"),
		"--unit", orPlaceholder(*unit, "SERVICE_UNIT")}
	if *action != "" {
		parts = append(parts, "--action", *action)
	}
	for _, certificate := range certificates {
		parts = append(parts, "--ca-sha256", distribution.CertificateSHA256(certificate))
	}
	for i, part := range parts {
		parts[i] = shellQuote(part)
	}
	for _, certificate := range certificates {
		fmt.Fprintf(stderr, "# CA %s\n", certificate.Subject)
	}
	if *id == "" || *name == "" || *unit == "" {
		fmt.Fprintln(stderr, "# Replace CLIENT_ID, CERTIFICATE_NAME, and SERVICE_UNIT before running the command.")
	}
	fmt.Fprintln(stdout, strings.Join(parts, " "))
	return 0
}

var (
	unitPattern = regexp.MustCompile(`^[A-Za-z0-9:_.@\\-]{1,255}$`)
	shellSafe   = regexp.MustCompile(`^[A-Za-z0-9_./:@=+-]+$`)
)

func orPlaceholder(value, placeholder string) string {
	if value == "" {
		return placeholder
	}
	return value
}

// shellQuote renders one POSIX shell word, so the printed line can be
// pasted without the shell reinterpreting any value.
func shellQuote(value string) string {
	if shellSafe.MatchString(value) {
		return value
	}
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}
