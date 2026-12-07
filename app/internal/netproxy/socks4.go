package netproxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"time"
)

// socks4Handshake bounds the exchange with a SOCKS4 proxy after the TCP
// connection: the transport dials apart from the request (its cancellation
// and deadline do not reach here), so a proxy that never answers would hold
// the dial for ever, and the next way would not be tried.
var socks4Handshake = 15 * time.Second

// lookupIP4 resolves a host to its IPv4 addresses (a variable for tests).
var lookupIP4 = func(ctx context.Context, host string) ([]net.IP, error) {
	return net.DefaultResolver.LookupIP(ctx, "ip4", host)
}

// socks4Dial dials addr through the SOCKS4 proxy at proxy, by dial. SOCKS4
// carries an IPv4 address, so a name is resolved here, as WinINet does: it
// works with every SOCKS4 and SOCKS4a server. A destination with only IPv6
// addresses cannot be reached this way.
func socks4Dial(proxy string, dial func(ctx context.Context, network, addr string) (net.Conn, error)) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, portText, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		port, err := strconv.Atoi(portText)
		if err != nil || port <= 0 || port > 65535 {
			return nil, fmt.Errorf("socks4: bad port in %s", addr)
		}
		ip := net.ParseIP(host).To4()
		if ip == nil {
			if net.ParseIP(host) != nil {
				return nil, fmt.Errorf("socks4: %s is not an IPv4 address", host)
			}
			ips, err := lookupIP4(ctx, host)
			if err != nil {
				return nil, err
			}
			for _, a := range ips {
				if ip = a.To4(); ip != nil {
					break
				}
			}
			if ip == nil {
				return nil, fmt.Errorf("socks4: %s has no IPv4 address", host)
			}
		}
		c, err := dial(ctx, "tcp", proxy)
		if err != nil {
			return nil, err
		}
		// The exchange ends in socks4Handshake at most, or sooner with the
		// dial's context.
		dl := time.Now().Add(socks4Handshake)
		if d, ok := ctx.Deadline(); ok && d.Before(dl) {
			dl = d
		}
		c.SetDeadline(dl)
		stop := context.AfterFunc(ctx, func() { c.SetDeadline(time.Unix(1, 0)) })
		err = socks4Connect(c, ip, port)
		if !stop() && err == nil {
			err = ctx.Err()
		}
		if err != nil {
			c.Close()
			return nil, err
		}
		c.SetDeadline(time.Time{})
		return c, nil
	}
}

// socks4Connect asks the proxy on c to connect to ip:port (VN 4, CD 1, no
// user id) and reads its answer: 90 is granted.
func socks4Connect(c net.Conn, ip net.IP, port int) error {
	req := []byte{4, 1, byte(port >> 8), byte(port), ip[0], ip[1], ip[2], ip[3], 0}
	if _, err := c.Write(req); err != nil {
		return fmt.Errorf("socks4: %w", err)
	}
	var resp [8]byte
	if _, err := io.ReadFull(c, resp[:]); err != nil {
		return fmt.Errorf("socks4: %w", err)
	}
	if resp[0] != 0 {
		return errors.New("socks4: not a SOCKS4 answer")
	}
	if resp[1] != 90 {
		return fmt.Errorf("socks4: the proxy refused the connection (%d)", resp[1])
	}
	return nil
}
