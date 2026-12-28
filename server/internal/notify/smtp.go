// SPDX-License-Identifier: AGPL-3.0-or-later

package notify

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"time"
)

// Security says how the connection to the mail server is encrypted.
type Security string

// The ways to encrypt it.
const (
	StartTLS    Security = "starttls" // after a start without encryption, as on port 587
	ImplicitTLS Security = "tls"      // from the start, as on port 465
	NoTLS       Security = "none"
)

// Mailer sends emails through one mail server.
type Mailer struct {
	Addr               string // host and port
	Security           Security
	Username, Password string // empty if the server needs none
	From               mail.Address

	roots *x509.CertPool // for tests; nil means those of the system
}

const (
	prepareTimeout = 45 * time.Second // until everything but the end of the message is sent
	answerTimeout  = 30 * time.Second // from then until the answer
)

// errUncertain means that the mail server got the whole message, but its answer did not arrive.
var errUncertain = errors.New("the mail server did not confirm that it got the message")

// send gives a message to the mail server. Before it sends the last line, without which the
// server throws the message away, it calls commit, and stops if that fails. After any error but
// errUncertain, the message was not sent.
func (m Mailer) send(ctx context.Context, to string, message []byte, commit func() error) error {
	host, _, err := net.SplitHostPort(m.Addr)
	if err != nil {
		return err
	}
	prepare, cancel := context.WithTimeout(ctx, prepareTimeout)
	defer cancel()
	config := &tls.Config{ServerName: host, RootCAs: m.roots, MinVersion: tls.VersionTLS12}
	var conn net.Conn
	if m.Security == ImplicitTLS {
		conn, err = (&tls.Dialer{Config: config}).DialContext(prepare, "tcp", m.Addr)
	} else {
		conn, err = new(net.Dialer).DialContext(prepare, "tcp", m.Addr)
	}
	if err != nil {
		return fmt.Errorf("connect to the mail server: %w", err)
	}
	defer func() { _ = conn.Close() }()
	// Closing the connection ends whatever is waiting for the server.
	stopWaiting := context.AfterFunc(prepare, func() { _ = conn.Close() })

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return fmt.Errorf("greet the mail server: %w", err)
	}
	if m.Security == StartTLS {
		if err := client.StartTLS(config); err != nil {
			return fmt.Errorf("start encryption with the mail server: %w", err)
		}
	}
	if m.Username != "" {
		if err := client.Auth(smtp.PlainAuth("", m.Username, m.Password, host)); err != nil {
			return fmt.Errorf("sign in to the mail server: %w", err)
		}
	}
	if err := client.Mail(m.From.Address); err != nil {
		return fmt.Errorf("the mail server refused the sender: %w", err)
	}
	if err := client.Rcpt(to); err != nil {
		return fmt.Errorf("the mail server refused the recipient: %w", err)
	}
	data, err := client.Data()
	if err != nil {
		return fmt.Errorf("the mail server refused the message: %w", err)
	}
	if _, err := data.Write(message); err != nil {
		return fmt.Errorf("send the message: %w", err)
	}

	if err := commit(); err != nil {
		return err
	}
	if !stopWaiting() {
		return fmt.Errorf("send the message: %w", context.Cause(prepare)) // the connection is closed
	}
	// From here on, stopping early would only leave it open whether the message was sent.
	answer, cancelAnswer := context.WithTimeout(context.WithoutCancel(ctx), answerTimeout)
	defer cancelAnswer()
	defer context.AfterFunc(answer, func() { _ = conn.Close() })()
	if err := data.Close(); err != nil {
		if refused, ok := errors.AsType[*textproto.Error](err); ok {
			return fmt.Errorf("the mail server refused the message: %w", refused)
		}
		return fmt.Errorf("%w: %w", errUncertain, err)
	}
	_ = client.Quit()
	return nil
}
