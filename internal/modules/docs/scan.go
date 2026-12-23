package docs

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/probe"
)

// The malware-scan hook: when the installation names a scanner (clamd's
// TCP address), every upload is sent to it with INSTREAM before it is
// stored.
//
// The scanner belongs to the installation, not to a tenant: only an
// administrator of the whole installation (the platform tenant, acting as
// themselves) sets its address, which may then be on the private network.
// Tenants use that scanner and cannot name one, so no tenant can make Core
// connect anywhere. Whoever set it, the connection never reaches a cloud
// metadata address, a link-local or a multicast address, checked against
// the address actually dialled. The scanner's answer is read up to 1 KB.

// checkScannerAddress accepts an empty address or host:port, never a
// metadata or link-local address written as such.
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
	if ip, err := netip.ParseAddr(host); err == nil && !scannerIP(ip) {
		return errors.New("the scanner cannot be a metadata, link-local or multicast address")
	}
	return nil
}

// scannerIP says whether Core may connect to ip for the scanner.
func scannerIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	return !probe.IsMetadata(ip) && !ip.IsLinkLocalUnicast() && !ip.IsLinkLocalMulticast() && !ip.IsMulticast() && !ip.IsUnspecified()
}

// scannerDialer checks the address actually dialled, after name lookup.
func scannerDialer(timeout time.Duration) *net.Dialer {
	return netguard.Guard(&net.Dialer{Timeout: timeout, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		ip, err := netip.ParseAddr(host)
		if err != nil {
			return err
		}
		if !scannerIP(ip) {
			return errors.New("the scanner address is blocked")
		}
		return nil
	}})
}

// installAdmin reports whether the caller administers the whole
// installation: an administrator of the platform tenant acting as
// themselves.
func installAdmin(ctx context.Context) bool {
	if tenant.Of(ctx) != tenant.Platform {
		return false
	}
	if _, delegated := platform.DelegationFrom(ctx); delegated {
		return false
	}
	return platform.ContextUser(ctx).Role == "admin"
}

// scanner is the installation's scanner: its address ("" for none) and the
// largest file it scans. It is the platform's setting, so it is read as the
// platform: inside a tenant the row is not visible otherwise, and every
// tenant uses the installation's scanner. An error means it could not be
// read (no settings saved yet is no scanner, not an error).
func (m *Module) scanner(ctx context.Context) (string, int, error) {
	var addr string
	var maxMB int
	err := m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT scanner_address,scanner_max_mb FROM docs_settings WHERE tenant_id=$1`, int64(tenant.Platform)).Scan(&addr, &maxMB)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", 25, nil
	}
	if err != nil {
		return "", 25, err
	}
	return addr, maxMB, nil
}

// scanTimeout bounds a scan.
var scanTimeout = 30 * time.Second

// errScanTooLarge is a file larger than the scanner scans: it is not
// scanned.
var errScanTooLarge = errors.New("larger than the scanner scans")

// maxScanReply is the most of the scanner's answer read.
const maxScanReply = 1024

// scanBytes sends data to clamd and answers the name of what it found
// ("" when clean), errScanTooLarge when the scanner would not take it
// whole, or another error when the scanner could not be asked.
func scanBytes(ctx context.Context, addr string, data []byte) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, scanTimeout)
	defer cancel()
	conn, err := scannerDialer(10*time.Second).DialContext(ctx, "tcp", addr)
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
			return "", scanWriteErr(conn, err)
		}
		if _, err := conn.Write(part); err != nil {
			return "", scanWriteErr(conn, err)
		}
	}
	binary.BigEndian.PutUint32(size, 0)
	if _, err := conn.Write(size); err != nil {
		return "", scanWriteErr(conn, err)
	}
	return parseScanReply(readReply(conn))
}

// readReply reads the scanner's answer, at most maxScanReply bytes, up to
// its NUL.
func readReply(conn net.Conn) string {
	r := io.LimitReader(conn, maxScanReply)
	buf := make([]byte, 0, maxScanReply)
	part := make([]byte, 256)
	for len(buf) < maxScanReply {
		n, err := r.Read(part)
		buf = append(buf, part[:n]...)
		if i := bytes.IndexByte(buf, 0); i >= 0 {
			buf = buf[:i]
			break
		}
		if err != nil {
			break
		}
	}
	return strings.TrimRight(string(buf), "\r\n")
}

// scanWriteErr: clamd closes the stream when it passes its size limit,
// after saying so; that answer is read when there is one.
func scanWriteErr(conn net.Conn, err error) error {
	if reply := readReply(conn); strings.Contains(reply, "size limit exceeded") {
		return errScanTooLarge
	}
	return err
}

func parseScanReply(reply string) (string, error) {
	switch {
	case strings.Contains(reply, "size limit exceeded"):
		return "", errScanTooLarge
	case strings.HasSuffix(reply, " OK"):
		return "", nil
	case strings.HasSuffix(reply, " FOUND"):
		name := strings.TrimSuffix(strings.TrimPrefix(reply, "stream: "), " FOUND")
		if name == "" || len(name) > 200 {
			name = "malware"
		}
		return name, nil
	}
	if len(reply) > 100 {
		reply = reply[:100]
	}
	return "", fmt.Errorf("the scanner answered %q", reply)
}

// Scanner reports whether the installation has a malware scanner and the
// largest file it checks in MB, for other modules (Remote Access file
// transfers).
func (m *Module) Scanner(ctx context.Context) (bool, int) {
	// Settings that cannot be read count as no scanner: the transfer is
	// refused rather than let through unscanned.
	addr, maxMB, err := m.scanner(ctx)
	return err == nil && addr != "", maxMB
}

// ErrScanTooLarge is a file larger than the scanner checks.
var ErrScanTooLarge = errScanTooLarge

// ScanBytes asks the installation's malware scanner about data: the name
// of what it found ("" when clean), ErrScanTooLarge, or an error when
// there is no scanner or it could not be asked.
func (m *Module) ScanBytes(ctx context.Context, data []byte) (string, error) {
	addr, maxMB, err := m.scanner(ctx)
	if err != nil {
		return "", err
	}
	if addr == "" {
		return "", errors.New("no malware scanner is set for this installation")
	}
	if len(data) > maxMB<<20 {
		return "", errScanTooLarge
	}
	return scanBytes(ctx, addr, data)
}
