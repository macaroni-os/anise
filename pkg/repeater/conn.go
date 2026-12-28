/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package repeater

import (
	"context"
	"net"
	"time"
)

// idleConn closes the connection if no data is received for the timeout.
// It's different from the timeout of a request: a big file could be
// downloaded slowly but a blocked server is detected.
type idleConn struct {
	net.Conn
	timeout time.Duration
}

func (c *idleConn) Read(p []byte) (int, error) {
	err := c.Conn.SetReadDeadline(time.Now().Add(c.timeout))
	if err != nil {
		return 0, err
	}
	return c.Conn.Read(p)
}

// Write restarts the timeout: a request could be sent on a connection
// that is waiting data from the end of the previous request.
func (c *idleConn) Write(p []byte) (int, error) {
	err := c.Conn.SetReadDeadline(time.Now().Add(c.timeout))
	if err != nil {
		return 0, err
	}
	return c.Conn.Write(p)
}

// DialIdleTimeout returns the dial function of an http transport.
func DialIdleTimeout(connect, idle time.Duration) func(context.Context, string, string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: connect}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dialer.DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return &idleConn{Conn: conn, timeout: idle}, nil
	}
}
