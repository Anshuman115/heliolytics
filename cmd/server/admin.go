package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/schema"
	"github.com/Anshuman115/heliolytics/internal/store"
	"github.com/jackc/pgx/v5"
)

const adminUsage = `Commands (DATABASE_URL must be the owner role):
  migrate        create the API role from APP_DB_PASSWORD and update the schema
  set-password   read a new password from standard input and sign out every device
  devices        list signed-in devices
  revoke ID      sign one device out
`

const maxPasswordInput = 4 << 10

// admin runs one owner command. The API process never needs this access.
func admin(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var err error
	switch command := strings.Join(args, " "); {
	case command == "migrate":
		err = migrate(ctx, stdout)
	case command == "set-password":
		err = withStore(ctx, func(st *store.Store) error { return setPassword(ctx, st, stdin, stdout) })
	case command == "devices":
		err = withStore(ctx, func(st *store.Store) error { return listDevices(ctx, st, stdout) })
	case len(args) == 2 && args[0] == "revoke":
		err = withStore(ctx, func(st *store.Store) error { return revoke(ctx, st, args[1], stdout) })
	default:
		_, _ = io.WriteString(stderr, adminUsage)
		return 2
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	return 0
}

func withStore(ctx context.Context, fn func(*store.Store) error) error {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return errors.New("DATABASE_URL is required")
	}
	st, err := store.New(ctx, url)
	if err != nil {
		return err
	}
	defer st.Close()
	return fn(st)
}

func migrate(ctx context.Context, stdout io.Writer) error {
	url, password := os.Getenv("DATABASE_URL"), os.Getenv("APP_DB_PASSWORD")
	if url == "" || password == "" {
		return errors.New("DATABASE_URL and APP_DB_PASSWORD are required")
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	if err := schema.EnsureAppRole(ctx, conn, password); err != nil {
		return err
	}
	applied, err := schema.Migrate(ctx, conn)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "schema is up to date (%d changes applied)\n", applied)
	return err
}

func setPassword(ctx context.Context, st *store.Store, stdin io.Reader, stdout io.Writer) error {
	input, err := io.ReadAll(io.LimitReader(stdin, maxPasswordInput))
	if err != nil {
		return err
	}
	password := strings.TrimRight(string(input), "\r\n")
	if err := auth.ValidatePassword(password); err != nil {
		return err
	}
	if err := st.SetPassword(ctx, auth.HashPassword(password)); err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, "password saved")
	return err
}

func listDevices(ctx context.Context, st *store.Store, stdout io.Writer) error {
	devices, err := st.Devices(ctx)
	if err != nil {
		return err
	}
	if len(devices) == 0 {
		_, err = fmt.Fprintln(stdout, "no devices are signed in")
		return err
	}
	table := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(table, "ID\tNAME\tTYPE\tSIGNED IN\tLAST SEEN")
	for _, device := range devices {
		_, _ = fmt.Fprintf(table, "%d\t%s\t%s\t%s\t%s\n", device.ID, device.Name, device.Client,
			device.CreatedAt.UTC().Format(time.DateOnly), device.LastSeenAt.UTC().Format("2006-01-02 15:04 UTC"))
	}
	return table.Flush()
}

func revoke(ctx context.Context, st *store.Store, text string, stdout io.Writer) error {
	id, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return errors.New("the device ID must be a number from the devices list")
	}
	found, err := st.RemoveDevice(ctx, id)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("no device has ID %d", id)
	}
	_, err = fmt.Fprintf(stdout, "device %d is signed out\n", id)
	return err
}
