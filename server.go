package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/certimate-go/certimate/pkg/plugin"
)

type accessConfig struct {
	From string `json:"from"`
	To   string `json:"to"`
}

func (*server) Process(ctx context.Context, req *plugin.Request, _ *slog.Logger) (*plugin.Result, error) {
	var access accessConfig
	if req.AccessConfigJSON != "" {
		if err := json.Unmarshal([]byte(req.AccessConfigJSON), &access); err != nil {
			return nil, errors.New("invalid notification access configuration")
		}
	}

	if strings.TrimSpace(access.From) == "" {
		return nil, errors.New("from is required")
	}
	if strings.TrimSpace(access.To) == "" {
		return nil, errors.New("to is required")
	}

	if err := notify(ctx, access, req.Notify.Subject, req.Notify.Message); err != nil {
		return nil, err
	}
	return &plugin.Result{Notify: &plugin.NotifyResult{}}, nil
}

func notify(ctx context.Context, access accessConfig, subject, message string) error {
	if strings.ContainsAny(access.From+access.To, "\r\n") {
		return errors.New("email addresses must not contain line breaks")
	}
	from, err := mail.ParseAddress(access.From)
	if err != nil {
		return errors.New("invalid sender address")
	}
	recipients, err := mail.ParseAddressList(access.To)
	if err != nil {
		return errors.New("invalid recipient address")
	}
	to := make([]string, 0, len(recipients))
	for _, recipient := range recipients {
		to = append(to, recipient.String())
	}

	var payload bytes.Buffer
	subject = strings.NewReplacer("\r", " ", "\n", " ").Replace(subject)
	fmt.Fprintf(&payload, "From: %s\r\nTo: %s\r\nSubject: %s\r\n", from, strings.Join(to, ", "), mime.QEncoding.Encode("UTF-8", subject))
	fmt.Fprintf(&payload, "Date: %s\r\n", time.Now().Format(time.RFC1123Z))
	payload.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n")
	body := quotedprintable.NewWriter(&payload)
	if _, err := io.WriteString(body, message); err != nil {
		return err
	}
	if err := body.Close(); err != nil {
		return err
	}

	path := os.Getenv("CERTIMATE_NOTIFY_SENDMAIL")
	if path == "" {
		path = "/usr/sbin/sendmail"
	}
	return runCommand(ctx, path, &payload, "-i", "-t", "-f"+from.Address)
}

func runCommand(ctx context.Context, path string, input io.Reader, args ...string) error {
	if !filepath.IsAbs(path) {
		return errors.New("configure an absolute path to the notification executable on the Certimate host")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	command := exec.CommandContext(ctx, path, args...)
	command.Stdin = input
	command.WaitDelay = time.Second
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return fmt.Errorf("notification command exited with status %d", exit.ExitCode())
		}
		return errors.New("could not run the notification executable")
	}
	return nil
}
