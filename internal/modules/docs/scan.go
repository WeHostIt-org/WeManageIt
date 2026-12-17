package docs

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/probe"
)

// The malware-scan hook: when Docs settings name a scanner (clamd's TCP
// address), every upload is sent to it with INSTREAM before it is stored.
// The address is one an administrator typed, so it may be on the private
// network; the connection goes through the outbound guard, which never
// reaches cloud metadata addresses.

// checkScannerAddress accepts an empty address or host:port.
func checkScannerAddress(addr string) error {
	if addr == "" {
		return nil
	}
	if len(addr) > 255 || strings.ContainsAny(addr, "/ \t\r\n@") {
		return errors.New("the scanner address is host:port, such as clamav:3310")
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" {
		return errors.New("the scanner address is host:port, such as clamav:3310")
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return errors.New("the scanner port is between 1 and 65535")
	}
	return nil
}

// scanTimeout bounds a scan.
var scanTimeout = 30 * time.Second

// scanBytes sends data to clamd and answers the name of what it found
// ("" when clean), or an error when the scanner could not be asked.
func scanBytes(ctx context.Context, addr string, data []byte) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, scanTimeout)
	defer cancel()
	conn, err := probe.GuardedDialer(true, 10*time.Second).DialContext(ctx, "tcp", addr)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if _, err := conn.Write([]byte("zINSTREAM\x00")); err != nil {
		return "", err
	}
	const chunk = 64 << 10
	size := make([]byte, 4)
	for off := 0; off < len(data); off += chunk {
		part := data[off:min(off+chunk, len(data))]
		binary.BigEndian.PutUint32(size, uint32(len(part)))
		if _, err := conn.Write(size); err != nil {
			return "", err
		}
		if _, err := conn.Write(part); err != nil {
			return "", err
		}
	}
	binary.BigEndian.PutUint32(size, 0)
	if _, err := conn.Write(size); err != nil {
		return "", err
	}
	reply, err := bufio.NewReader(conn).ReadString(0)
	if err != nil && reply == "" {
		return "", err
	}
	reply = strings.TrimRight(reply, "\x00\r\n")
	if len(reply) > 300 {
		reply = reply[:300]
	}
	switch {
	case strings.HasSuffix(reply, " OK"):
		return "", nil
	case strings.HasSuffix(reply, " FOUND"):
		name := strings.TrimSuffix(strings.TrimPrefix(reply, "stream: "), " FOUND")
		if name == "" {
			name = "malware"
		}
		return name, nil
	}
	return "", fmt.Errorf("the scanner answered %q", reply)
}
