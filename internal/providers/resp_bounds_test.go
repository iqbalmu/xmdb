package providers

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// hostileRESPServer accepts one connection, replies with the given payload,
// and holds the connection open until the client gives up.
func hostileRESPServer(t *testing.T, payload string) *DBConfig {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		// Drain the client command so the payload is read as the reply.
		_, _ = bufio.NewReader(conn).ReadString('\n')
		_, _ = io.WriteString(conn, payload)
		// Keep the connection open briefly so reads are not plain EOF races.
		time.Sleep(2 * time.Second)
	}()
	return &DBConfig{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port}
}

// TestRESPParserRejectsHostileReplies guards against the crashes a hostile
// server could previously trigger: make() overflow panics on huge bulk/array
// lengths, a stack overflow on deeply nested arrays, and unbounded buffering
// on an unterminated inline line. Every case must return an error.
func TestRESPParserRejectsHostileReplies(t *testing.T) {
	prov := NewRedisProvider()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	deepNesting := strings.Repeat("*1\r\n", respMaxDepth+8) + "+x\r\n"
	longLine := "+" + strings.Repeat("A", respMaxLineLen+2) + "\r\n"

	cases := []struct {
		name    string
		payload string
	}{
		{"bulk length overflow", "$9223372036854775807\r\n"},
		{"array length overflow", "*9223372036854775807\r\n"},
		{"nesting beyond depth cap", deepNesting},
		{"inline line beyond length cap", longLine},
		{"bulk length over limit", fmt.Sprintf("$%d\r\n", respMaxBulkLen+1)},
		{"array length over limit", fmt.Sprintf("*%d\r\n", respMaxArrayLen+1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := hostileRESPServer(t, tc.payload)
			// A panic here fails the test run; the contract is an error.
			if err := prov.Ping(ctx, cfg); err == nil {
				t.Fatalf("Ping() accepted hostile reply, want error")
			}
		})
	}
}
