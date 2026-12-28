// SPDX-License-Identifier: AGPL-3.0-or-later

// Package smtptest is a mail server for tests. It keeps what it gets and sends nothing on.
package smtptest

import (
	"bufio"
	"crypto/tls"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"strings"
	"sync"
	"testing"
)

// Message is an email that the server got.
type Message struct {
	To, Subject, Body string
	Header            mail.Header
	SignedIn          string // the AUTH line, if any
	Encrypted         bool
}

// Answer decides what happens at the end of a message.
type Answer int

// The answers. Lose keeps the message but closes the connection without saying so, as if the
// client had stopped before it could read the answer.
const (
	Accept Answer = iota
	Refuse
	Lose
)

// Server is a running mail server.
type Server struct {
	Addr string

	tls      *tls.Config
	mu       sync.Mutex
	messages []Message
	answers  []Answer
	unended  int
}

// New starts a server that stops with the test. It offers STARTTLS if config is not nil.
func New(t testing.TB, config *tls.Config) *Server {
	t.Helper()
	listener, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	s := &Server{Addr: listener.Addr().String(), tls: config}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go s.serve(conn)
		}
	}()
	return s
}

// Next sets the answers to the next messages. After those, the server accepts everything.
func (s *Server) Next(answers ...Answer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answers = answers
}

// Messages returns what the server got, in order.
func (s *Server) Messages() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Message{}, s.messages...)
}

// Unfinished returns how many clients started a message but did not end it.
func (s *Server) Unfinished() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unended
}

func (s *Server) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	in := bufio.NewReader(conn)
	say := func(line string) { _, _ = fmt.Fprint(conn, line+"\r\n") }
	var m Message
	say("220 test")
	for {
		line, err := in.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSpace(line)
		switch verb := strings.ToUpper(strings.SplitN(line, " ", 2)[0]); verb {
		case "EHLO":
			if s.tls != nil && !m.Encrypted {
				say("250-STARTTLS")
			}
			say("250 AUTH PLAIN")
		case "STARTTLS":
			if s.tls == nil {
				say("502 not here")
				continue
			}
			say("220 go on")
			secured := tls.Server(conn, s.tls)
			conn, in, m.Encrypted = secured, bufio.NewReader(secured), true
		case "AUTH":
			m.SignedIn = line
			say("235 ok")
		case "RCPT":
			m.To = strings.Trim(line[len("RCPT TO:"):], "<>")
			say("250 ok")
		case "DATA":
			say("354 go on")
			var raw strings.Builder
			for {
				line, err := in.ReadString('\n')
				if err != nil {
					s.mu.Lock()
					s.unended++
					s.mu.Unlock()
					return
				}
				if line == ".\r\n" {
					break
				}
				raw.WriteString(strings.TrimPrefix(line, "."))
			}
			switch s.keep(m, raw.String()) {
			case Accept:
				say("250 kept")
			case Refuse:
				say("451 try later")
			case Lose:
				return
			}
		case "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func (s *Server) keep(m Message, raw string) Answer {
	s.mu.Lock()
	defer s.mu.Unlock()
	answer := Accept
	if len(s.answers) > 0 {
		answer, s.answers = s.answers[0], s.answers[1:]
	}
	if answer == Refuse {
		return answer
	}
	parsed, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		m.Subject = "invalid: " + err.Error()
	} else {
		body, _ := io.ReadAll(quotedprintable.NewReader(parsed.Body))
		m.Header, m.Body = parsed.Header, strings.ReplaceAll(string(body), "\r\n", "\n")
		m.Subject, _ = new(mime.WordDecoder).DecodeHeader(parsed.Header.Get("Subject"))
	}
	s.messages = append(s.messages, m)
	return answer
}
