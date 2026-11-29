// Command migrate-tenant moves one tenant from an old tenant id to a new UUID:
// database rows, the tenant record, queued jobs and the tenant's files. See
// doc/runbooks/tenant-id-migration.md (project root) before using it.
//
//	migrate-tenant -old 360iq -new <uuid>           dry run: counts only
//	migrate-tenant -old 360iq -new <uuid> -apply    make the changes
//
// Connection settings come from the environment, never from flags, so they do
// not end up in shell history or in the output:
//
//	TENANTMOVE_DATABASE_URL  PostgreSQL URL of the database owner (not the app role)
//	MINIO_URL, MINIO_ACCESS_KEY, MINIO_SECRET_KEY  object storage (not needed with -skip-files)
//
// Stop the application before -apply. The command refuses while other roles
// hold sessions on the database.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"strings"

	"backend/internal/tenantmove"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

// run returns the exit code: 0 done, 1 refused or failed, 2 bad usage.
func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("migrate-tenant", flag.ContinueOnError)
	fs.SetOutput(stderr)
	oldID := fs.String("old", "", "current tenant id (for example 360iq)")
	newID := fs.String("new", "", "new tenant id, a lowercase UUID")
	apply := fs.Bool("apply", false, "make the changes (without it: dry run, counts only)")
	skipFiles := fs.Bool("skip-files", false, "do not check or copy object storage (only for an environment without tenant files)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(stderr, "unexpected arguments:", strings.Join(fs.Args(), " "))
		return 2
	}
	if err := tenantmove.Validate(*oldID, *newID); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}

	dsn := getenv("TENANTMOVE_DATABASE_URL")
	if dsn == "" {
		fmt.Fprintln(stderr, "TENANTMOVE_DATABASE_URL is not set")
		return 2
	}
	var store tenantmove.ObjectStore
	if !*skipFiles {
		s, err := minioStore(getenv)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		store = s
	}

	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		// the driver error can quote the connection string; do not print it
		fmt.Fprintln(stderr, "cannot connect to the database (check TENANTMOVE_DATABASE_URL)")
		return 1
	}
	if sqlDB, err := db.DB(); err == nil {
		defer sqlDB.Close()
		if err := sqlDB.PingContext(ctx); err != nil {
			fmt.Fprintln(stderr, "cannot connect to the database (check TENANTMOVE_DATABASE_URL)")
			return 1
		}
	}

	rep, err := tenantmove.Run(ctx, db, tenantmove.Options{
		OldID: *oldID, NewID: *newID, Apply: *apply,
		Store: store, SkipFiles: *skipFiles, Out: stderr,
	})
	fmt.Fprintln(stdout)
	rep.Write(stdout)
	if err != nil {
		fmt.Fprintln(stderr, "\nNot completed:", err)
		if errors.Is(err, tenantmove.ErrInvalidID) {
			return 2
		}
		return 1
	}
	return 0
}

func minioStore(getenv func(string) string) (tenantmove.ObjectStore, error) {
	raw := getenv("MINIO_URL")
	if raw == "" {
		return nil, errors.New("MINIO_URL is not set (use -skip-files only when the environment has no tenant files)")
	}
	endpoint, secure := raw, false
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		u, err := url.Parse(raw)
		if err != nil {
			return nil, errors.New("MINIO_URL is not a valid URL")
		}
		endpoint, secure = u.Host, u.Scheme == "https"
	}
	c, err := minio.New(endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(getenv("MINIO_ACCESS_KEY"), getenv("MINIO_SECRET_KEY"), ""),
		Secure: secure,
	})
	if err != nil {
		return nil, errors.New("cannot set up the MinIO client (check MINIO_URL)")
	}
	return tenantmove.MinioStore{Client: c}, nil
}
