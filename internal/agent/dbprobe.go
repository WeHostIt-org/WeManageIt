package agent

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// probeTimeout bounds one database integrity probe.
const probeTimeout = 30 * time.Minute

// runProbe runs a built-in database integrity probe on restored data
// below root (the restore test's directory, where each snapshot path is at
// its own path). It only reads: no database server starts and no command a
// policy chose runs. Where the engine's own read-only tool is installed
// (sqlite3, pg_restore, pg_controldata) it is used as well, and the
// answer says how deep the probe went.
func runProbe(ctx context.Context, p agentprotocol.BackupProbe, root string, out io.Writer) agentprotocol.BackupCheckRun {
	r := agentprotocol.BackupCheckRun{Name: agentprotocol.ProbeCheckName(p), Status: "passed"}
	fmt.Fprintf(out, "Running the %s.\n", r.Name)
	started := time.Now()
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	note, err := probeDatabase(ctx, p, root)
	r.Seconds = time.Since(started).Seconds()
	r.Output = note
	if err != nil {
		r.Status, r.Error, r.ExitCode = "failed", err.Error(), 1
		if ctx.Err() == context.DeadlineExceeded {
			r.Error = fmt.Sprintf("Did not finish within %s", probeTimeout)
		}
	}
	if len(r.Output) > 4096 {
		r.Output = r.Output[len(r.Output)-4096:]
	}
	fmt.Fprintf(out, "  %s: %s. %s\n", r.Name, r.Status, strings.TrimSpace(r.Output+" "+r.Error))
	return r
}

func probeDatabase(ctx context.Context, p agentprotocol.BackupProbe, root string) (string, error) {
	if !slices.Contains(agentprotocol.ProbeEngines, p.Engine) {
		return "", errors.New("This agent does not know the probe " + p.Engine)
	}
	file, info, err := restoredPath(root, p.Path)
	if err != nil {
		return "", err
	}
	switch p.Engine {
	case "sqlite":
		if !info.Mode().IsRegular() {
			return "", errors.New("Not a database file")
		}
		return probeSQLite(ctx, file, info.Size())
	case "postgres-dump":
		return probePostgresDump(ctx, file, info)
	case "mysql-dump":
		if !info.Mode().IsRegular() {
			return "", errors.New("Not a dump file")
		}
		return probeTrailer(ctx, file, "-- Dump completed", "The dump ends with its completion line, so it was written to the end")
	default:
		if !info.IsDir() {
			return "", errors.New("Not a PostgreSQL data directory")
		}
		return probePostgresData(ctx, file)
	}
}

// restoredPath finds a snapshot path below root without following any
// link: every part of it must be a real directory, and the last a real
// file or directory.
func restoredPath(root, p string) (string, os.FileInfo, error) {
	if !strings.HasPrefix(p, "/") || path.Clean(p) != p || p == "/" || strings.ContainsAny(p, "\x00\r\n") {
		return "", nil, errors.New("The probe's path is not an absolute path in the snapshot")
	}
	at := root
	parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
	var info os.FileInfo
	for i, part := range parts {
		at = filepath.Join(at, part)
		var err error
		if info, err = os.Lstat(at); err != nil {
			return "", nil, errors.New(p + " was not restored: the backup does not hold it, or the restore test did not include it")
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", nil, errors.New(p + " is a link after the restore; a probe never follows links")
		}
		if i < len(parts)-1 && !info.IsDir() {
			return "", nil, errors.New(p + " was not restored")
		}
	}
	return at, info, nil
}

// probeSQLite checks a database file's header, page size and size, then
// has sqlite3 check every page when it is installed.
func probeSQLite(ctx context.Context, file string, size int64) (string, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	head := make([]byte, 100)
	_, err = io.ReadFull(f, head)
	f.Close()
	if err != nil || string(head[:16]) != "SQLite format 3\x00" {
		return "", errors.New("Not an SQLite database: the file's header is missing or damaged")
	}
	pageSize := int64(binary.BigEndian.Uint16(head[16:18]))
	if pageSize == 1 {
		pageSize = 65536
	}
	if pageSize < 512 || pageSize&(pageSize-1) != 0 {
		return "", fmt.Errorf("The header gives an impossible page size (%d)", pageSize)
	}
	if size%pageSize != 0 {
		return "", fmt.Errorf("The file is %d bytes, not a whole number of %d-byte pages: it was cut short", size, pageSize)
	}
	pages, counter, validFor := int64(binary.BigEndian.Uint32(head[28:32])), binary.BigEndian.Uint32(head[24:28]), binary.BigEndian.Uint32(head[92:96])
	// A write-ahead log or shared-memory file beside it must be a plain
	// file: sqlite3 would follow a link to anywhere.
	hasWAL := false
	for _, side := range []string{"-wal", "-shm"} {
		li, err := os.Lstat(file + side)
		if err != nil {
			continue
		}
		if !li.Mode().IsRegular() {
			return "", fmt.Errorf("The database's %s file is not a plain file (a link or device), so it was not opened", side)
		}
		if side == "-wal" {
			hasWAL = true
		}
	}
	if pages > 0 && counter == validFor && !hasWAL && pages != size/pageSize {
		return "", fmt.Errorf("The header counts %d pages but the file holds %d: it was cut short or changed while it was copied", pages, size/pageSize)
	}
	note := fmt.Sprintf("Header, page size (%d) and size (%d pages) are consistent.", pageSize, size/pageSize)
	if hasWAL {
		note += " A write-ahead log came back with it; the page check reads the database file alone."
	}
	tool, err := exec.LookPath("sqlite3")
	if err != nil {
		return note + " sqlite3 is not installed on this Server, so the pages themselves were not checked.", nil
	}
	// Read-only and immutable (sqlite3 writes nothing, not even a log),
	// and -safe (no extensions, no ATTACH, no shell commands).
	answer, err := probeTool(ctx, tool, "-readonly", "-safe", "file:"+(&url.URL{Path: file}).EscapedPath()+"?mode=ro&immutable=1", "PRAGMA integrity_check;")
	if strings.Contains(answer, "-safe") && strings.Contains(strings.ToLower(answer), "unknown option") {
		return note + " sqlite3 on this Server is too old for its safe mode, so the pages themselves were not checked.", nil
	}
	first, _, _ := strings.Cut(strings.TrimSpace(answer), "\n")
	if err != nil || strings.TrimSpace(first) != "ok" {
		return note, fmt.Errorf("sqlite3 integrity_check: %s", firstNonEmptyLine(answer, err))
	}
	return note + " sqlite3 integrity_check answered ok.", nil
}

// probePostgresDump checks a pg_dump archive: a custom or directory
// archive by its header and, when pg_restore is installed, its table of
// contents; a plain dump by its completion line.
func probePostgresDump(ctx context.Context, file string, info os.FileInfo) (string, error) {
	archive := file
	if info.IsDir() {
		archive = filepath.Join(file, "toc.dat")
		if li, err := os.Lstat(archive); err != nil || !li.Mode().IsRegular() {
			return "", errors.New("Not a directory-format dump: it has no toc.dat")
		}
	} else if !info.Mode().IsRegular() {
		return "", errors.New("Not a dump file")
	}
	f, err := os.Open(archive)
	if err != nil {
		return "", err
	}
	magic := make([]byte, 5)
	n, _ := io.ReadFull(f, magic)
	f.Close()
	if string(magic[:n]) != "PGDMP" {
		if info.IsDir() {
			return "", errors.New("toc.dat is not a pg_dump table of contents")
		}
		return probeTrailer(ctx, file, "-- PostgreSQL database dump complete", "The plain dump ends with its completion line, so it was written to the end")
	}
	note := "The archive has pg_dump's header."
	tool, err := exec.LookPath("pg_restore")
	if err != nil {
		return note + " pg_restore is not installed on this Server, so its table of contents was not read.", nil
	}
	answer, err := probeTool(ctx, tool, "--list", file)
	if err != nil {
		return note, fmt.Errorf("pg_restore --list: %s", firstNonEmptyLine(answer, err))
	}
	entries := 0
	for line := range strings.SplitSeq(answer, "\n") {
		if line != "" && !strings.HasPrefix(line, ";") {
			entries++
		}
	}
	return note + fmt.Sprintf(" pg_restore read its table of contents: %d entries.", entries), nil
}

// probePostgresData checks a PostgreSQL data directory's version file and
// control file and, when pg_controldata is installed, reads the cluster's
// state from it.
func probePostgresData(ctx context.Context, dir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "PG_VERSION"))
	version := strings.TrimSpace(string(raw))
	if err != nil || version == "" || strings.Trim(version, "0123456789.") != "" {
		return "", errors.New("Not a PostgreSQL data directory: PG_VERSION is missing or damaged")
	}
	control, err := os.Lstat(filepath.Join(dir, "global", "pg_control"))
	if err != nil || !control.Mode().IsRegular() || control.Size() != 8192 {
		return "", errors.New("global/pg_control is missing or not 8192 bytes")
	}
	note := "PostgreSQL " + version + " data directory with its control file."
	tool, err := exec.LookPath("pg_controldata")
	if err != nil {
		return note + " pg_controldata is not installed on this Server, so the control file was not read.", nil
	}
	answer, err := probeTool(ctx, tool, "-D", dir)
	if err != nil {
		return note, fmt.Errorf("pg_controldata: %s", firstNonEmptyLine(answer, err))
	}
	for line := range strings.SplitSeq(answer, "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(k) == "Database cluster state" {
			state := strings.TrimSpace(v)
			note += " pg_controldata reads the control file; the cluster state is " + state + "."
			if state == "in production" {
				note += " A copy of a running server needs its write-ahead log to start."
			}
			return note, nil
		}
	}
	return note, errors.New("pg_controldata did not give the cluster's state")
}

// maxProbeBytes caps what a dump probe reads, after decompression: a gzip
// stream that expands without end is refused rather than read.
var maxProbeBytes int64 = 256 << 30

// probeTrailer reads the end of a plain or gzip dump for the line a
// complete dump ends with. It stops when ctx ends.
func probeTrailer(ctx context.Context, file, want, passed string) (string, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	br := bufio.NewReader(f)
	var r io.Reader = br
	compressed := false
	if magic, _ := br.Peek(2); len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return "", errors.New("The gzip file is damaged")
		}
		defer gz.Close()
		r, compressed = gz, true
	}
	end := &tail{}
	n, err := io.Copy(end, io.LimitReader(ctxReader{ctx, r}, maxProbeBytes+1))
	if err != nil {
		return "", fmt.Errorf("The dump could not be read to its end: %v", err)
	}
	if n > maxProbeBytes {
		return "", fmt.Errorf("The dump expands past %d bytes, so it was not read to its end", maxProbeBytes)
	}
	if !strings.Contains(end.String(), want) {
		return "", errors.New("The dump does not end with \"" + want + "\": it was cut short or did not finish")
	}
	if compressed {
		passed += "; the gzip stream was read whole"
	}
	return passed + ".", nil
}

// probeTool runs a database's own read-only tool with a plain
// environment, and answers the end of its output.
func probeTool(ctx context.Context, tool string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, tool, args...)
	platform.IsolateCommand(cmd)
	cmd.Env = []string{"LC_ALL=C", "PATH=" + os.Getenv("PATH")}
	var output tail
	stdout := &capped{max: 1 << 20}
	cmd.Stdout, cmd.Stderr = io.MultiWriter(stdout, &output), &output
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	if err == nil {
		return stdout.buf.String(), nil
	}
	return output.String(), err
}

func firstNonEmptyLine(s string, err error) string {
	for line := range strings.SplitSeq(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			if len(line) > 300 {
				line = line[:300]
			}
			return line
		}
	}
	if err != nil {
		return err.Error()
	}
	return "no answer"
}

// ctxReader stops reading when its context ends.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
