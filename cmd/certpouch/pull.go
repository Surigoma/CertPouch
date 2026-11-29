package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Surigoma/CertPouch/internal/client"
	"github.com/Surigoma/CertPouch/internal/config"
	"github.com/Surigoma/CertPouch/internal/deployment"
	"github.com/Surigoma/CertPouch/internal/distribution"
	"github.com/Surigoma/CertPouch/internal/pki"
	"github.com/Surigoma/CertPouch/internal/storage"
)

func runPull(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("pull", flag.ContinueOnError)
	flags.SetOutput(stderr)
	path := flags.String("config", "", "path to the client YAML configuration")
	dryRun := flags.Bool("dry-run", false, "preview certificate changes")
	bootstrap := flags.Bool("bootstrap", false, "deploy only certificates without a current generation, without running service actions")
	if code, ok := parseFlags(flags, args, stdout, stderr); !ok {
		return code
	}
	if *path == "" || flags.NArg() != 0 {
		fmt.Fprintln(stderr, "Usage: certpouch pull [--dry-run] [--bootstrap] --config PATH")
		return 2
	}
	logger := slog.New(slog.NewJSONHandler(stderr, nil))
	// Each certificate has its own lock, rollback and sync state, so one
	// failure is reported and the remaining certificates are still handled.
	failed := make(map[string]bool)
	report := func(name string, err error) {
		failed[name] = true
		fmt.Fprintf(stderr, "%s: %v\n", name, err)
	}
	// Bootstrap never runs service actions, so interrupted transactions are
	// left to a regular pull, which reapplies the previous generation.
	if !*dryRun && !*bootstrap {
		local, err := config.LoadLocalClient(*path)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		for _, target := range local.Targets {
			if _, err := os.Lstat(filepath.Join(target.Destination, ".pull-lock")); os.IsNotExist(err) {
				continue
			}
			session, _, err := beginTarget(ctx, target)
			if err == nil {
				err = session.Close()
			}
			if err != nil {
				report(target.Name, err)
			}
		}
	}
	cfg, err := config.LoadClient(*path)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	remote, err := client.NewWithAuthentication(cfg.URL, cfg.ID, cfg.Token, cfg.TLSRoots, cfg.TLSCertificate, cfg.Auth)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	defer remote.CloseIdleConnections()
	inventory, err := remote.Inventory(ctx)
	if err != nil {
		logger.Error("pull failed", "client_id", cfg.ID, "operation", "pull", "result", "failed", "error_category", "inventory")
		fmt.Fprintln(stderr, err)
		return 1
	}
	targets := slices.Clone(cfg.Targets)
	slices.SortFunc(targets, func(a, b config.Target) int { return strings.Compare(a.Name, b.Name) })
	targetLogger := logger.With("client_id", cfg.ID)
	for _, target := range targets {
		if failed[target.Name] {
			continue
		}
		if ctx.Err() != nil {
			report(target.Name, fmt.Errorf("not processed: %w", ctx.Err()))
			continue
		}
		var item client.PlannedCertificate
		if *dryRun {
			var plan []client.PlannedCertificate
			plan, err = client.Plan([]config.Target{target}, inventory, time.Now())
			if err == nil {
				item = plan[0]
				if *bootstrap && item.Action == "update" {
					item.Action = "present"
				}
			} else {
				targetLogger.Error("pull planning failed", "certificate_name", target.Name, "operation", "pull", "result", "failed", "error_category", "planning")
			}
		} else if *bootstrap {
			item, err = bootstrapTarget(ctx, remote, target, inventory, targetLogger)
		} else {
			item, err = applyTarget(ctx, remote, target, inventory, targetLogger)
		}
		if err != nil {
			report(target.Name, err)
			continue
		}
		if _, err := fmt.Fprintf(stdout, "%s\t%s\t%s\n", item.Name, item.Action, item.Version); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	if len(failed) != 0 {
		fmt.Fprintf(stderr, "%d of %d certificates failed\n", len(failed), len(targets))
		return 1
	}
	return 0
}

func applyTarget(ctx context.Context, remote *client.Client, target config.Target, inventory []distribution.Metadata, logger *slog.Logger) (item client.PlannedCertificate, err error) {
	item.Name = target.Name
	session, apply, err := beginTarget(ctx, target)
	if err != nil {
		logger.Error("pull failed", "certificate_name", target.Name, "operation", "pull", "result", "failed", "error_category", "recovery")
		return item, err
	}
	defer func() { err = errors.Join(err, session.Close()) }()
	category := "planning"
	defer func() {
		if err != nil {
			logger.Error("pull failed", "certificate_name", target.Name, "operation", "pull", "result", "failed", "error_category", category)
			err = errors.Join(err, deployment.RecordSyncFailure(target.StateFile, category))
		}
	}()
	plan, err := client.Plan([]config.Target{target}, inventory, time.Now())
	if err != nil {
		return item, err
	}
	item = plan[0]
	for _, metadata := range inventory {
		if metadata.Name != target.Name {
			continue
		}
		if item.Action != "unchanged" {
			category = "download"
			bundle, err := remote.Fetch(ctx, metadata, target.Policy)
			if err != nil {
				return item, err
			}
			category = "deployment"
			if err := session.Install(ctx, metadata.Version, bundle, apply); err != nil {
				return item, err
			}
		}
		category = "state"
		if err := deployment.RecordSync(target.StateFile, deployment.SyncState{
			Version: metadata.Version, Fingerprint: metadata.Fingerprint, SyncedAt: time.Now().UTC(),
		}); err != nil {
			return item, fmt.Errorf("record successful synchronization: %w", err)
		}
		return item, nil
	}
	return item, fmt.Errorf("selected certificate is missing")
}

// bootstrapTarget places the first generation before the consuming service
// exists, such as a container that mounts the destination on its first start.
// It neither runs the service action nor verifies TLS, and it leaves an
// existing generation untouched so that regular pulls own every update.
func bootstrapTarget(ctx context.Context, remote *client.Client, target config.Target, inventory []distribution.Metadata, logger *slog.Logger) (item client.PlannedCertificate, err error) {
	item.Name = target.Name
	opts, _, err := targetOptions(target)
	if err != nil {
		return item, err
	}
	if _, err := os.Lstat(filepath.Join(target.Destination, ".pull-lock")); err == nil {
		logger.Error("bootstrap failed", "certificate_name", target.Name, "operation", "bootstrap", "result", "failed", "error_category", "recovery")
		return item, fmt.Errorf("an interrupted deployment is pending; run a regular pull or recover it manually before bootstrapping")
	} else if !os.IsNotExist(err) {
		return item, err
	}
	session, err := deployment.Begin(opts)
	if err != nil {
		logger.Error("bootstrap failed", "certificate_name", target.Name, "operation", "bootstrap", "result", "failed", "error_category", "recovery")
		return item, err
	}
	defer func() { err = errors.Join(err, session.Close()) }()
	category := "planning"
	defer func() {
		if err != nil {
			logger.Error("bootstrap failed", "certificate_name", target.Name, "operation", "bootstrap", "result", "failed", "error_category", category)
			err = errors.Join(err, deployment.RecordSyncFailure(target.StateFile, category))
		}
	}()
	now := time.Now()
	plan, err := client.Plan([]config.Target{target}, inventory, now)
	if err != nil {
		return item, err
	}
	item = plan[0]
	switch item.Action {
	case "update":
		// Report a broken generation instead of hiding it behind success; a
		// regular pull replaces it and reapplies the service.
		_, bundle, _, err := storage.LoadDeployment(target.Destination)
		if err == nil {
			_, err = pki.Validate(bundle, target.Policy, now)
		}
		if err != nil {
			return item, fmt.Errorf("existing generation failed local validation; run a regular pull: %w", err)
		}
		item.Action = "present"
		return item, nil
	case "unchanged", "install":
	default:
		return item, fmt.Errorf("unexpected plan action %q", item.Action)
	}
	for _, metadata := range inventory {
		if metadata.Name != target.Name {
			continue
		}
		if item.Action == "install" {
			category = "download"
			bundle, err := remote.Fetch(ctx, metadata, target.Policy)
			if err != nil {
				return item, err
			}
			category = "deployment"
			if err := session.Install(ctx, metadata.Version, bundle, func(context.Context) error { return nil }); err != nil {
				return item, err
			}
		}
		category = "state"
		if err := deployment.RecordSync(target.StateFile, deployment.SyncState{
			Version: metadata.Version, Fingerprint: metadata.Fingerprint, SyncedAt: time.Now().UTC(),
		}); err != nil {
			return item, fmt.Errorf("record successful synchronization: %w", err)
		}
		return item, nil
	}
	return item, fmt.Errorf("selected certificate is missing")
}

func targetOptions(target config.Target) (deployment.Options, func(context.Context) error, error) {
	if len(target.CommandArgs) != 0 {
		return deployment.ConfigureCommand(target.Destination, target.Owner, target.Group,
			target.CertificateMode, target.PrivateKeyMode, target.CommandArgs, target.CommandTimeout)
	}
	opts, apply, err := deployment.Configure(target.Destination, target.Owner, target.Group,
		target.CertificateMode, target.PrivateKeyMode, target.Unit, target.Action)
	opts.RecoveryTimeout = deployment.SystemdTimeout
	return opts, apply, err
}

func beginTarget(ctx context.Context, target config.Target) (*deployment.Session, func(context.Context) error, error) {
	opts, apply, err := targetOptions(target)
	if err != nil {
		return nil, nil, err
	}
	if target.TLSAddress != "" {
		timeout := target.TLSVerifyTimeout
		if timeout == 0 {
			timeout = deployment.DefaultTLSProbeTimeout
		}
		probe, err := deployment.NewTLSProbe(target.TLSAddress, target.TLSServerName, target.Policy.Roots, timeout)
		if err != nil {
			return nil, nil, err
		}
		if opts.RecoveryTimeout > time.Duration(math.MaxInt64)-timeout {
			return nil, nil, fmt.Errorf("deployment and TLS verification timeouts exceed the supported duration")
		}
		opts.RecoveryTimeout += timeout
		activate := apply
		apply = func(ctx context.Context) error {
			_, bundle, present, err := storage.LoadDeployment(target.Destination)
			if err != nil {
				return fmt.Errorf("load active generation for TLS verification: %w", err)
			}
			if !present {
				return fmt.Errorf("active generation is missing for TLS verification")
			}
			leaf, err := pki.DescribeLeaf(bundle.CertificatePEM)
			if err != nil {
				return err
			}
			if err := activate(ctx); err != nil {
				return err
			}
			return probe.Wait(ctx, leaf.Fingerprint)
		}
	}
	session, err := deployment.BeginRecovering(ctx, opts, apply)
	return session, apply, err
}
