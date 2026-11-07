package flows

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The Files group: Read File and Write File (the workspace's Storage),
// Convert to File, Extract from File, Compress and Decompress. Their
// files are in the binary data store (binstore.go).

// WorkspaceFiles opens a workspace's Storage for a run; the storage module
// provides it.
type WorkspaceFiles interface {
	// Files opens it as the run's user; write needs an operator or above.
	Files(ctx context.Context, workspace, userID, job string, write bool) (FileStore, error)
}

// FileStore is a workspace's Storage, by key under its prefix.
type FileStore interface {
	Get(ctx context.Context, key string) (io.ReadCloser, StoredObject, error)
	Put(ctx context.Context, key string, body io.Reader, size int64, contentType string) error
	Exists(ctx context.Context, key string) (bool, error)
	// List lists keys under prefix (all levels), up to limit.
	List(ctx context.Context, prefix string, limit int) ([]StoredObject, error)
}

// StoredObject is a file in a workspace's Storage.
type StoredObject struct {
	Key         string
	Size        int64
	ContentType string
	Modified    time.Time
}

const (
	maxReadFiles      = 1000
	maxArchiveEntries = 10000
	maxExpandRatio    = 200
)

func init() {
	for _, t := range []NodeType{readFileNode{}, writeFileNode{}, convertToFileNode{}, extractFromFileNode{}, compressNode{}, decompressNode{}} {
		registerNode(t)
	}
}

var binaryPropertyParam = ParamSpec{Name: "binaryProperty", Label: "Binary property", Type: "string", Default: "data",
	Description: "The name of the item's file to use, under binary."}

// WriteFile stores a file the node makes, for this run.
func (c *NodeCall) WriteFile(ctx context.Context, body io.Reader, name, mimeType string) (BinaryRef, error) {
	return c.r.m.writeBinary(ctx, c.r.p.WorkspaceID, c.r.id, &c.r.store.binary, body, name, mimeType)
}

// OpenFile opens one of the run's files.
func (c *NodeCall) OpenFile(ctx context.Context, ref BinaryRef) (io.ReadCloser, BinaryFile, error) {
	f, err := c.r.m.binaryFile(ctx, ref.ID, c.r.p.WorkspaceID)
	if err != nil {
		return nil, f, fmt.Errorf("the file %q is not in the binary data store", ref.FileName)
	}
	rc, err := c.r.m.openBinary(ctx, f)
	return rc, f, err
}

// ReadFile reads one of the run's files into memory, up to limit bytes.
func (c *NodeCall) ReadFile(ctx context.Context, ref BinaryRef, limit int64) ([]byte, error) {
	b, _, err := c.r.m.readBinary(ctx, ref, c.r.p.WorkspaceID, limit)
	return b, err
}

// itemFile is the item's file named prop.
func itemFile(it Item, i int, prop string) (BinaryRef, error) {
	if prop == "" {
		prop = "data"
	}
	if ref, ok := it.Binary[prop]; ok && ref.ID != "" {
		return ref, nil
	}
	if len(it.Binary) == 0 {
		return BinaryRef{}, fmt.Errorf("item %d has no files; this node reads the file named %q under binary", i, prop)
	}
	names := make([]string, 0, len(it.Binary))
	for k := range it.Binary {
		names = append(names, k)
	}
	slices.Sort(names)
	return BinaryRef{}, fmt.Errorf("item %d has no file %q; its files are %s", i, prop, strings.Join(names, ", "))
}

// storage opens the workspace's Storage for the run.
func (c *NodeCall) storage(ctx context.Context, write bool) (FileStore, error) {
	if c.r.m.Storage == nil {
		return nil, errors.New("workspace Storage is not available")
	}
	return c.r.m.Storage.Files(ctx, c.r.p.WorkspaceID, c.r.actor.ID, c.r.id, write)
}

func withFile(it Item, prop string, ref BinaryRef) Item {
	b := make(map[string]BinaryRef, len(it.Binary)+1)
	for k, v := range it.Binary {
		b[k] = v
	}
	b[prop] = ref
	it.Binary = b
	return it
}

// knownTypes are common extensions' types, the same on every system (the
// system's table can differ: Windows calls .csv an Excel file).
var knownTypes = map[string]string{".csv": "text/csv", ".tsv": "text/tab-separated-values", ".txt": "text/plain", ".log": "text/plain", ".md": "text/markdown",
	".json": "application/json", ".ndjson": "application/x-ndjson", ".xml": "application/xml", ".yaml": "application/yaml", ".yml": "application/yaml",
	".html": "text/html", ".htm": "text/html", ".pdf": "application/pdf", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
	".gif": "image/gif", ".webp": "image/webp", ".svg": "image/svg+xml", ".zip": "application/zip", ".gz": "application/gzip", ".tgz": "application/gzip",
	".tar": "application/x-tar", ".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", ".mp3": "audio/mpeg", ".wav": "audio/wav",
	".mp4": "video/mp4", ".webm": "video/webm"}

// mimeTypeOf guesses a file's type from its name, else its first bytes.
func mimeTypeOf(name string, head []byte) string {
	if t, ok := knownTypes[strings.ToLower(path.Ext(name))]; ok {
		return t
	}
	if t := mime.TypeByExtension(strings.ToLower(path.Ext(name))); t != "" {
		return cleanMime(t)
	}
	if len(head) > 0 {
		return cleanMime(http.DetectContentType(head))
	}
	return "application/octet-stream"
}

// --- Read File -----------------------------------------------------------

type readFileNode struct{}

func (readFileNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.readFile", Version: 1, Title: "Read File", Group: "files", Mode: "once", Icon: "file-input", Docs: "flow-nodes/read-file.md",
		Description: "Reads files from the workspace's Storage into items: a key, a folder pattern such as reports/*.csv, or a file reference.",
		Parameters: []ParamSpec{
			{Name: "key", Label: "Key or pattern", Type: "string", Required: true,
				Description: "A key in the workspace's Storage; * and ? match within one folder. An Action's file reference ({\"s3\": key}) works too."},
			binaryPropertyParam,
		}}
}
func (readFileNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (readFileNode) Check(n *Node, problem func(string, ...any)) {
	if strings.TrimSpace(paramString(n, "key")) == "" && n.Parameters["key"] == nil {
		problem("give a key or pattern to read")
	}
}

// storageKey is a key from a parameter: text, or a file reference.
func storageKey(v any) string {
	if m, ok := v.(map[string]any); ok {
		return strings.TrimSpace(str(m["s3"]))
	}
	return strings.TrimSpace(str(v))
}

func (readFileNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	in := c.input0()
	if len(in) == 0 {
		in = []Item{{JSON: map[string]any{}}}
	}
	store, err := c.storage(ctx, false)
	if err != nil {
		return nil, err
	}
	prop := optionOr(c.Node, "binaryProperty", "data")
	var out []Item
	for i := range in {
		p, err := c.ParamsFor(i)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		key := storageKey(p["key"])
		if key == "" {
			return nil, fmt.Errorf("item %d: the key is empty", i)
		}
		keys := []StoredObject{{Key: key}}
		if strings.ContainsAny(key, "*?[") {
			dir := key[:strings.IndexAny(key, "*?[")]
			if j := strings.LastIndex(dir, "/"); j >= 0 {
				dir = dir[:j+1]
			} else {
				dir = ""
			}
			list, err := store.List(ctx, dir, maxReadFiles*10)
			if err != nil {
				return nil, fmt.Errorf("item %d: could not list %s: %w", i, nameOr(dir), err)
			}
			keys = keys[:0]
			for _, o := range list {
				if ok, err := path.Match(key, o.Key); err != nil {
					return nil, fmt.Errorf("item %d: %q is not a valid pattern", i, key)
				} else if ok {
					keys = append(keys, o)
				}
			}
		}
		for _, o := range keys {
			if len(out) >= maxReadFiles {
				return nil, fmt.Errorf("the pattern matches over %d files; read fewer at a time", maxReadFiles)
			}
			body, obj, err := store.Get(ctx, o.Key)
			if err != nil {
				return nil, fmt.Errorf("item %d: could not read %s: %w", i, o.Key, err)
			}
			br := bufio.NewReader(body)
			head, _ := br.Peek(512)
			t := obj.ContentType
			if t == "" || t == "application/octet-stream" {
				t = mimeTypeOf(o.Key, head)
			}
			ref, err := c.WriteFile(ctx, br, path.Base(o.Key), t)
			body.Close()
			if err != nil {
				return nil, fmt.Errorf("%s: %w", o.Key, err)
			}
			j := map[string]any{"key": o.Key, "size": ref.Size, "contentType": ref.MimeType}
			if !obj.Modified.IsZero() {
				j["modified"] = obj.Modified.UTC().Format(time.RFC3339)
			}
			out = append(out, Item{JSON: j, Binary: map[string]BinaryRef{prop: ref}, PairedItem: []Pair{{Item: i}}})
		}
	}
	return one(out), nil
}

// --- Write File ----------------------------------------------------------

type writeFileNode struct{}

func (writeFileNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.writeFile", Version: 1, Title: "Write File", Group: "files", Mode: "once", Icon: "file-output", Docs: "flow-nodes/write-file.md",
		Description: "Writes each item's file to the workspace's Storage, and adds a file reference Actions can take.",
		Parameters: []ParamSpec{
			{Name: "key", Label: "Key", Type: "string", Required: true, Description: "Where to write it, such as reports/{{ $json.name }}.csv."},
			binaryPropertyParam,
			{Name: "ifExists", Label: "If the file exists", Type: "options", Options: []string{"overwrite", "fail"}, Default: "overwrite"},
		}}
}
func (writeFileNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (writeFileNode) Check(n *Node, problem func(string, ...any)) {
	if strings.TrimSpace(paramString(n, "key")) == "" {
		problem("give a key to write to")
	}
	checkOption(n, "ifExists", []string{"overwrite", "fail"}, problem)
}
func (writeFileNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	in := c.input0()
	if len(in) == 0 {
		return one(nil), nil
	}
	store, err := c.storage(ctx, true)
	if err != nil {
		return nil, err
	}
	prop := optionOr(c.Node, "binaryProperty", "data")
	fail := paramString(c.Node, "ifExists") == "fail"
	out := make([]Item, 0, len(in))
	for i, it := range in {
		p, err := c.ParamsFor(i)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		key := storageKey(p["key"])
		ref, err := itemFile(it, i, prop)
		if err != nil {
			return nil, err
		}
		if fail {
			if ok, err := store.Exists(ctx, key); err != nil {
				return nil, fmt.Errorf("item %d: %w", i, err)
			} else if ok {
				return nil, fmt.Errorf("item %d: %s exists already", i, key)
			}
		}
		rc, f, err := c.OpenFile(ctx, ref)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		err = store.Put(ctx, key, rc, f.Size, f.MimeType)
		rc.Close()
		if err != nil {
			return nil, fmt.Errorf("item %d: could not write %s: %w", i, key, err)
		}
		o := it
		o.JSON = cloneJSON(it.JSON)
		o.JSON["file"] = map[string]any{"s3": key, "size": f.Size, "contentType": f.MimeType}
		o.PairedItem = []Pair{{Item: i}}
		out = append(out, o)
	}
	return one(out), nil
}

func cloneJSON(j map[string]any) map[string]any {
	out := make(map[string]any, len(j)+1)
	for k, v := range j {
		out[k] = v
	}
	return out
}

// --- Convert to File -----------------------------------------------------

var fileFormats = []string{"csv", "tsv", "json", "ndjson", "xlsx", "text", "base64"}

type convertToFileNode struct{}

func (convertToFileNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.convertToFile", Version: 1, Title: "Convert to File", Group: "files", Mode: "once", Icon: "file-down", Docs: "flow-nodes/convert-to-file.md",
		Description: "Turns items into a file: CSV, TSV, JSON, NDJSON or XLSX of all items, or text or base64 from a field of each.",
		Parameters: []ParamSpec{
			{Name: "format", Label: "Format", Type: "options", Options: fileFormats, Default: "csv", Required: true},
			{Name: "jsonMode", Label: "Items", Type: "options", Options: []string{"allItems", "eachItem"}, Default: "allItems", ShowWhen: show("format", "json")},
			{Name: "fields", Label: "Columns", Type: "fieldList", Description: "The fields to include, in order; empty includes every field.", ShowWhen: show("format", []string{"csv", "tsv", "xlsx"})},
			{Name: "header", Label: "Header row", Type: "boolean", Default: true, ShowWhen: show("format", []string{"csv", "tsv", "xlsx"})},
			{Name: "delimiter", Label: "Delimiter", Type: "string", Default: ",", ShowWhen: show("format", "csv")},
			{Name: "sheetName", Label: "Sheet name", Type: "string", Default: "Sheet1", ShowWhen: show("format", "xlsx")},
			{Name: "sourceField", Label: "Field", Type: "string", Default: "data", Description: "The field holding the text, or the base64.", ShowWhen: show("format", []string{"text", "base64"})},
			{Name: "fileName", Label: "File name", Type: "string", Description: "Defaults to file.<format>."},
			{Name: "mimeType", Label: "MIME type", Type: "string", Description: "Defaults to the format's type."},
			binaryPropertyParam,
		}}
}
func (convertToFileNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (convertToFileNode) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "format", fileFormats, problem)
	checkOption(n, "jsonMode", []string{"allItems", "eachItem"}, problem)
	if d := paramString(n, "delimiter"); utf8Len(d) > 1 {
		problem("the delimiter is one character")
	}
}

func utf8Len(s string) int { return len([]rune(s)) }

var formatTypes = map[string]string{"csv": "text/csv", "tsv": "text/tab-separated-values", "json": "application/json", "ndjson": "application/x-ndjson",
	"xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "text": "text/plain", "base64": "application/octet-stream"}

var formatExt = map[string]string{"csv": "csv", "tsv": "tsv", "json": "json", "ndjson": "ndjson", "xlsx": "xlsx", "text": "txt", "base64": "bin"}

// cellText is a value as CSV and spreadsheet text: objects and lists as
// JSON.
func cellText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case map[string]any, []any:
		b, _ := json.Marshal(x)
		return string(b)
	}
	return fmt.Sprint(v)
}

// columns are the fields to write: the chosen ones, or every top-level
// field in the order they first appear.
func columns(items []Item, chosen []string) []string {
	if len(chosen) > 0 {
		return chosen
	}
	seen := map[string]bool{}
	var out []string
	for _, it := range items {
		keys := make([]string, 0, len(it.JSON))
		for k := range it.JSON {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	return out
}

func fileFields(v any) []string {
	var out []string
	if l, ok := v.([]any); ok {
		for _, x := range l {
			if s := strings.TrimSpace(str(x)); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

func (convertToFileNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	in := c.input0()
	format := optionOr(c.Node, "format", "csv")
	prop := optionOr(c.Node, "binaryProperty", "data")
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	name := func(p map[string]any) string {
		if n := strings.TrimSpace(str(p["fileName"])); n != "" {
			return n
		}
		return "file." + formatExt[format]
	}
	typ := func(p map[string]any) string {
		if t := strings.TrimSpace(str(p["mimeType"])); t != "" {
			return t
		}
		return formatTypes[format]
	}
	all := func(data []byte) ([][]Item, error) {
		if int64(len(data)) > c.r.m.settings(ctx).Binary.maxFile() {
			return nil, &limitError{"the file would be over the limit for one file"}
		}
		ref, err := c.WriteFile(ctx, bytes.NewReader(data), name(p), typ(p))
		if err != nil {
			return nil, err
		}
		pairs := make([]Pair, len(in))
		for i := range in {
			pairs[i] = Pair{Item: i}
		}
		return one([]Item{{JSON: map[string]any{"fileName": ref.FileName, "size": ref.Size}, Binary: map[string]BinaryRef{prop: ref}, PairedItem: pairs}}), nil
	}
	switch format {
	case "csv", "tsv":
		var buf bytes.Buffer
		w := csv.NewWriter(&buf)
		w.Comma = ','
		if format == "tsv" {
			w.Comma = '\t'
		} else if d := []rune(str(p["delimiter"])); len(d) == 1 {
			w.Comma = d[0]
		}
		cols := columns(in, fileFields(p["fields"]))
		if boolParam(c.Node, "header", true) {
			_ = w.Write(cols)
		}
		for _, it := range in {
			row := make([]string, len(cols))
			for k, col := range cols {
				v, _ := lookup(it.JSON, col)
				row[k] = cellText(v)
			}
			if err := w.Write(row); err != nil {
				return nil, err
			}
			if buf.Len() > maxParseBytes {
				return nil, &limitError{fmt.Sprintf("the file would be over the %s a node builds in memory", mib(maxParseBytes))}
			}
		}
		w.Flush()
		return all(buf.Bytes())
	case "xlsx":
		cols := columns(in, fileFields(p["fields"]))
		var rows [][]any
		if boolParam(c.Node, "header", true) {
			h := make([]any, len(cols))
			for k, col := range cols {
				h[k] = col
			}
			rows = append(rows, h)
		}
		for _, it := range in {
			row := make([]any, len(cols))
			for k, col := range cols {
				v, _ := lookup(it.JSON, col)
				row[k] = v
			}
			rows = append(rows, row)
		}
		sheet := strings.TrimSpace(str(p["sheetName"]))
		data, err := xlsxWrite(sheet, rows)
		if err != nil {
			return nil, err
		}
		return all(data)
	case "ndjson":
		var buf bytes.Buffer
		for _, it := range in {
			b, _ := json.Marshal(it.JSON)
			buf.Write(b)
			buf.WriteByte('\n')
		}
		return all(buf.Bytes())
	case "json":
		if optionOr(c.Node, "jsonMode", "allItems") == "allItems" {
			data, _ := json.MarshalIndent(jsonOf(in), "", "  ")
			return all(data)
		}
	}
	// One file per item: JSON of each, text or base64 from a field.
	out := make([]Item, 0, len(in))
	for i, it := range in {
		ip, err := c.ParamsFor(i)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		var data []byte
		switch format {
		case "json":
			data, _ = json.MarshalIndent(it.JSON, "", "  ")
		case "text":
			v, ok := lookup(it.JSON, optionOr(c.Node, "sourceField", "data"))
			if !ok {
				return nil, fmt.Errorf("item %d has no field %q", i, optionOr(c.Node, "sourceField", "data"))
			}
			data = []byte(cellText(v))
		case "base64":
			field := optionOr(c.Node, "sourceField", "data")
			v, ok := lookup(it.JSON, field)
			if !ok {
				return nil, fmt.Errorf("item %d has no field %q", i, field)
			}
			s := strings.TrimSpace(str(v))
			if _, after, ok := strings.Cut(s, ";base64,"); ok && strings.HasPrefix(s, "data:") {
				s = after
			}
			data, err = base64.StdEncoding.DecodeString(s)
			if err != nil {
				if data, err = base64.RawStdEncoding.DecodeString(s); err != nil {
					return nil, fmt.Errorf("item %d: %s is not base64", i, field)
				}
			}
		}
		ref, err := c.WriteFile(ctx, bytes.NewReader(data), name(ip), typ(ip))
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		o := withFile(it, prop, ref)
		o.PairedItem = []Pair{{Item: i}}
		out = append(out, o)
	}
	return one(out), nil
}

// --- Extract from File ---------------------------------------------------

type extractFromFileNode struct{}

func (extractFromFileNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.extractFromFile", Version: 1, Title: "Extract from File", Group: "files", Mode: "once", Icon: "file-up", Docs: "flow-nodes/extract-from-file.md",
		Description: "Reads each item's file into items: rows of CSV, TSV or XLSX, JSON or NDJSON, or the text or base64 of the file into a field.",
		Parameters: []ParamSpec{
			{Name: "format", Label: "Format", Type: "options", Options: fileFormats, Default: "csv", Required: true},
			binaryPropertyParam,
			{Name: "header", Label: "First row is the header", Type: "boolean", Default: true, ShowWhen: show("format", []string{"csv", "tsv", "xlsx"})},
			{Name: "delimiter", Label: "Delimiter", Type: "string", Default: ",", ShowWhen: show("format", "csv")},
			{Name: "sheet", Label: "Sheet", Type: "string", Description: "Defaults to the first sheet.", ShowWhen: show("format", "xlsx")},
			{Name: "range", Label: "Range", Type: "string", Description: "Such as A1:D200; empty reads the whole sheet.", ShowWhen: show("format", "xlsx")},
			{Name: "destinationField", Label: "Field", Type: "string", Default: "data", ShowWhen: show("format", []string{"text", "base64"})},
		}}
}
func (extractFromFileNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (extractFromFileNode) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "format", fileFormats, problem)
	if d := paramString(n, "delimiter"); utf8Len(d) > 1 {
		problem("the delimiter is one character")
	}
	if r := paramString(n, "range"); r != "" && !strings.Contains(r, "{{") {
		if _, err := parseXlsxRange(r); err != nil {
			problem("%v", err)
		}
	}
}

// rowsToItems turns table rows into items, with the first as the header
// or columns named column_1, column_2 and so on.
func rowsToItems(rows [][]any, header bool, src int) []Item {
	var names []string
	if header && len(rows) > 0 {
		for k, v := range rows[0] {
			n := strings.TrimSpace(cellText(v))
			if n == "" {
				n = "column_" + strconv.Itoa(k+1)
			}
			names = append(names, n)
		}
		rows = rows[1:]
	}
	out := make([]Item, 0, len(rows))
	for _, row := range rows {
		j := map[string]any{}
		empty := true
		for k, v := range row {
			n := "column_" + strconv.Itoa(k+1)
			if k < len(names) {
				n = names[k]
			}
			j[n] = v
			if v != nil && v != "" {
				empty = false
			}
		}
		if empty {
			continue
		}
		for k := len(row); k < len(names); k++ {
			j[names[k]] = nil
		}
		out = append(out, Item{JSON: j, PairedItem: []Pair{{Item: src}}})
	}
	return out
}

func (extractFromFileNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	in := c.input0()
	format := optionOr(c.Node, "format", "csv")
	prop := optionOr(c.Node, "binaryProperty", "data")
	var out []Item
	for i, it := range in {
		ref, err := itemFile(it, i, prop)
		if err != nil {
			return nil, err
		}
		p, err := c.ParamsFor(i)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		data, err := c.ReadFile(ctx, ref, maxParseBytes)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		name := nameOr(ref.FileName)
		var got []Item
		switch format {
		case "csv", "tsv":
			r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
			r.FieldsPerRecord, r.LazyQuotes = -1, true
			r.Comma = ','
			if format == "tsv" {
				r.Comma = '\t'
			} else if d := []rune(str(p["delimiter"])); len(d) == 1 {
				r.Comma = d[0]
			}
			var rows [][]any
			for {
				rec, err := r.Read()
				if err == io.EOF {
					break
				}
				if err != nil {
					return nil, fmt.Errorf("item %d: %s is not valid %s: %w", i, name, strings.ToUpper(format), err)
				}
				row := make([]any, len(rec))
				for k, v := range rec {
					row[k] = v
				}
				rows = append(rows, row)
				if len(rows) > maxNodeItems+1 {
					return nil, fmt.Errorf("item %d: %s has over %d rows, more than a node outputs", i, name, maxNodeItems)
				}
			}
			got = rowsToItems(rows, boolParam(c.Node, "header", true), i)
		case "xlsx":
			rng, err := parseXlsxRange(str(p["range"]))
			if err != nil {
				return nil, fmt.Errorf("item %d: %w", i, err)
			}
			rows, err := xlsxRead(data, strings.TrimSpace(str(p["sheet"])), rng)
			if err != nil {
				return nil, fmt.Errorf("item %d: %s: %w", i, name, err)
			}
			got = rowsToItems(rows, boolParam(c.Node, "header", true), i)
		case "json":
			var v any
			if err := json.Unmarshal(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), &v); err != nil {
				return nil, fmt.Errorf("item %d: %s is not valid JSON", i, name)
			}
			list, ok := v.([]any)
			if !ok {
				list = []any{v}
			}
			for _, e := range list {
				got = append(got, jsonItem(e, i))
			}
		case "ndjson":
			sc := bufio.NewScanner(bytes.NewReader(data))
			sc.Buffer(make([]byte, 64<<10), maxItemBytes*2)
			line := 0
			for sc.Scan() {
				line++
				t := bytes.TrimSpace(sc.Bytes())
				if len(t) == 0 {
					continue
				}
				var v any
				if err := json.Unmarshal(t, &v); err != nil {
					return nil, fmt.Errorf("item %d: line %d of %s is not valid JSON", i, line, name)
				}
				got = append(got, jsonItem(v, i))
			}
			if err := sc.Err(); err != nil {
				return nil, fmt.Errorf("item %d: %s: %w", i, name, err)
			}
		case "text", "base64":
			field := optionOr(c.Node, "destinationField", "data")
			o := it
			o.JSON = cloneJSON(it.JSON)
			if format == "text" {
				o.JSON[field] = strings.ToValidUTF8(string(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))), "�")
			} else {
				o.JSON[field] = base64.StdEncoding.EncodeToString(data)
			}
			o.PairedItem = []Pair{{Item: i}}
			got = []Item{o}
		}
		out = append(out, got...)
		if len(out) > maxNodeItems {
			return nil, fmt.Errorf("the files have over %d rows or items, more than a node outputs", maxNodeItems)
		}
	}
	return one(out), nil
}

func jsonItem(v any, src int) Item {
	if obj, ok := v.(map[string]any); ok {
		return Item{JSON: obj, PairedItem: []Pair{{Item: src}}}
	}
	return Item{JSON: map[string]any{"data": v}, PairedItem: []Pair{{Item: src}}}
}

// --- Compress ------------------------------------------------------------

type compressNode struct{}

func (compressNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.compress", Version: 1, Title: "Compress", Group: "files", Mode: "once", Icon: "file-archive", Docs: "flow-nodes/compress.md",
		Description: "Puts items' files into a ZIP archive (all items' into one, or one per item), or gzips each file.",
		Parameters: []ParamSpec{
			{Name: "format", Label: "Format", Type: "options", Options: []string{"zip", "gzip"}, Default: "zip"},
			{Name: "zipMode", Label: "Archives", Type: "options", Options: []string{"allItems", "eachItem"}, Default: "allItems", ShowWhen: show("format", "zip")},
			{Name: "binaryProperties", Label: "Files", Type: "string", Description: "The item's files to include, separated by commas; empty includes all of them."},
			{Name: "archiveName", Label: "Archive name", Type: "string", Default: "archive.zip", ShowWhen: show("format", "zip")},
			{Name: "level", Label: "Compression", Type: "options", Options: []string{"default", "fastest", "smallest", "none"}, Default: "default"},
			{Name: "outputProperty", Label: "Output binary property", Type: "string", Default: "data", ShowWhen: show("format", "zip")},
		}}
}
func (compressNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (compressNode) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "format", []string{"zip", "gzip"}, problem)
	checkOption(n, "zipMode", []string{"allItems", "eachItem"}, problem)
	checkOption(n, "level", []string{"default", "fastest", "smallest", "none"}, problem)
}

func flateLevel(s string) int {
	switch s {
	case "fastest":
		return flate.BestSpeed
	case "smallest":
		return flate.BestCompression
	case "none":
		return flate.NoCompression
	}
	return flate.DefaultCompression
}

// chosenFiles are an item's files to compress, by property name.
func chosenFiles(it Item, i int, list string) ([]string, error) {
	var names []string
	if strings.TrimSpace(list) == "" {
		for k := range it.Binary {
			names = append(names, k)
		}
		slices.Sort(names)
		return names, nil
	}
	for _, n := range strings.Split(list, ",") {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		if _, err := itemFile(it, i, n); err != nil {
			return nil, err
		}
		names = append(names, n)
	}
	return names, nil
}

func (compressNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	in := c.input0()
	level := flateLevel(paramString(c.Node, "level"))
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	list := str(p["binaryProperties"])
	if optionOr(c.Node, "format", "zip") == "gzip" {
		out := make([]Item, 0, len(in))
		for i, it := range in {
			names, err := chosenFiles(it, i, list)
			if err != nil {
				return nil, err
			}
			o := it
			for _, n := range names {
				ref := it.Binary[n]
				gz, err := c.pipe(ctx, ref.FileName+".gz", "application/gzip", func(w io.Writer) error {
					rc, _, err := c.OpenFile(ctx, ref)
					if err != nil {
						return err
					}
					defer rc.Close()
					zw, err := gzip.NewWriterLevel(w, level)
					if err != nil {
						return err
					}
					zw.Name = ref.FileName
					if _, err = io.Copy(zw, rc); err != nil {
						return err
					}
					return zw.Close()
				})
				if err != nil {
					return nil, fmt.Errorf("item %d: %w", i, err)
				}
				o = withFile(o, n, gz)
			}
			o.PairedItem = []Pair{{Item: i}}
			out = append(out, o)
		}
		return one(out), nil
	}
	outProp := optionOr(c.Node, "outputProperty", "data")
	archive := func(name string, items []Item, first int) (BinaryRef, error) {
		used := map[string]bool{}
		return c.pipe(ctx, name, "application/zip", func(w io.Writer) error {
			zw := zip.NewWriter(w)
			zw.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) { return flate.NewWriter(out, level) })
			for k, it := range items {
				names, err := chosenFiles(it, first+k, list)
				if err != nil {
					return err
				}
				for _, n := range names {
					ref := it.Binary[n]
					entry := uniqueFileName(used, cleanFileName(ref.FileName), n)
					rc, _, err := c.OpenFile(ctx, ref)
					if err != nil {
						return err
					}
					method := zip.Deflate
					if level == flate.NoCompression {
						method = zip.Store
					}
					fw, err := zw.CreateHeader(&zip.FileHeader{Name: entry, Method: method, Modified: time.Now()})
					if err == nil {
						_, err = io.Copy(fw, rc)
					}
					rc.Close()
					if err != nil {
						return err
					}
				}
			}
			return zw.Close()
		})
	}
	if optionOr(c.Node, "zipMode", "allItems") == "allItems" {
		name := strings.TrimSpace(str(p["archiveName"]))
		if name == "" {
			name = "archive.zip"
		}
		ref, err := archive(name, in, 0)
		if err != nil {
			return nil, err
		}
		pairs := make([]Pair, len(in))
		for i := range in {
			pairs[i] = Pair{Item: i}
		}
		return one([]Item{{JSON: map[string]any{"fileName": ref.FileName, "size": ref.Size}, Binary: map[string]BinaryRef{outProp: ref}, PairedItem: pairs}}), nil
	}
	out := make([]Item, 0, len(in))
	for i, it := range in {
		ip, err := c.ParamsFor(i)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		name := strings.TrimSpace(str(ip["archiveName"]))
		if name == "" {
			name = "archive.zip"
		}
		ref, err := archive(name, []Item{it}, i)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		out = append(out, Item{JSON: cloneJSON(it.JSON), Binary: map[string]BinaryRef{outProp: ref}, PairedItem: []Pair{{Item: i}}})
	}
	return one(out), nil
}

// uniqueFileName is name, or name (2), name (3)… when an archive has it.
func uniqueFileName(used map[string]bool, name, fallback string) string {
	if name == "" {
		name = fallback
	}
	out := name
	for k := 2; used[out]; k++ {
		ext := path.Ext(name)
		out = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), k, ext)
	}
	used[out] = true
	return out
}

// pipe stores what write writes, as it writes it.
func (c *NodeCall) pipe(ctx context.Context, name, mimeType string, write func(io.Writer) error) (BinaryRef, error) {
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := write(pw)
		pw.CloseWithError(err)
		done <- err
	}()
	ref, err := c.WriteFile(ctx, pr, name, mimeType)
	pr.CloseWithError(errors.New("stopped"))
	werr := <-done
	if err != nil {
		return ref, err
	}
	return ref, werr
}

// --- Decompress ----------------------------------------------------------

type decompressNode struct{}

func (decompressNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.decompress", Version: 1, Title: "Decompress", Group: "files", Mode: "once", Icon: "package-open", Docs: "flow-nodes/decompress.md",
		Description: "Unpacks ZIP, gzip, tar and tar.gz archives: one item per file, or all files on one item.",
		Parameters: []ParamSpec{
			binaryPropertyParam,
			{Name: "output", Label: "Output", Type: "options", Options: []string{"eachFile", "oneItem"}, Default: "eachFile"},
			{Name: "outputPrefix", Label: "File name prefix", Type: "string", Default: "file_", ShowWhen: show("output", "oneItem"),
				Description: "Files go under binary as file_0, file_1 and so on."},
		}}
}
func (decompressNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (decompressNode) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "output", []string{"eachFile", "oneItem"}, problem)
}

// entryPath cleans an archive entry's path; "" refuses it (absolute,
// leaving the archive, or a drive).
func entryPath(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	if strings.HasPrefix(name, "/") || (len(name) > 1 && name[1] == ':') {
		return ""
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return ""
		}
	}
	name = path.Clean(name)
	if name == "." || name == "" || strings.ContainsAny(name, "\x00") {
		return ""
	}
	return name
}

// archiveKind is zip, gzip, tar or tgz, from a file's name, type and
// first bytes.
func archiveKind(name, typ string, head []byte) string {
	n := strings.ToLower(name)
	switch {
	case bytes.HasPrefix(head, []byte("PK\x03\x04")) || bytes.HasPrefix(head, []byte("PK\x05\x06")):
		return "zip"
	case bytes.HasPrefix(head, []byte{0x1f, 0x8b}):
		if strings.HasSuffix(n, ".tgz") || strings.HasSuffix(n, ".tar.gz") || typ == "application/x-gtar" {
			return "tgz"
		}
		return "gzip"
	case len(head) >= 262 && string(head[257:262]) == "ustar":
		return "tar"
	case strings.HasSuffix(n, ".tar"):
		return "tar"
	}
	return ""
}

func (decompressNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	in := c.input0()
	prop := optionOr(c.Node, "binaryProperty", "data")
	each := optionOr(c.Node, "output", "eachFile") == "eachFile"
	var out []Item
	for i, it := range in {
		ref, err := itemFile(it, i, prop)
		if err != nil {
			return nil, err
		}
		p, err := c.ParamsFor(i)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		prefix := strings.TrimSpace(str(p["outputPrefix"]))
		if prefix == "" {
			prefix = "file_"
		}
		var files []BinaryRef
		var paths []string
		add := func(name string, r io.Reader) error {
			if len(files) >= maxArchiveEntries {
				return fmt.Errorf("the archive has over %d files", maxArchiveEntries)
			}
			br := bufio.NewReader(r)
			head, _ := br.Peek(512)
			f, err := c.WriteFile(ctx, br, path.Base(name), mimeTypeOf(name, head))
			if err != nil {
				return err
			}
			files, paths = append(files, f), append(paths, name)
			return nil
		}
		if err := c.unpack(ctx, ref, add); err != nil {
			return nil, fmt.Errorf("item %d: %s: %w", i, nameOr(ref.FileName), err)
		}
		if each {
			for k, f := range files {
				out = append(out, Item{JSON: map[string]any{"path": paths[k], "fileName": f.FileName, "size": f.Size},
					Binary: map[string]BinaryRef{prop: f}, PairedItem: []Pair{{Item: i}}})
			}
		} else {
			o := Item{JSON: cloneJSON(it.JSON), Binary: map[string]BinaryRef{}, PairedItem: []Pair{{Item: i}}}
			list := make([]any, len(files))
			for k, f := range files {
				o.Binary[prefix+strconv.Itoa(k)] = f
				list[k] = paths[k]
			}
			o.JSON["files"] = list
			out = append(out, o)
		}
		if len(out) > maxNodeItems {
			return nil, fmt.Errorf("the archives have over %d files, more than a node outputs", maxNodeItems)
		}
	}
	return one(out), nil
}

// ratioReader stops reading past max bytes: an archive expanding more
// than maxExpandRatio times its size is refused.
type ratioReader struct {
	r    io.Reader
	n    *int64
	max  int64
	size int64
}

func (r ratioReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if *r.n += int64(n); *r.n > r.max {
		return n, &limitError{fmt.Sprintf("the archive expands to over %d times its size (%s); it is refused as a likely archive bomb", maxExpandRatio, size(r.size))}
	}
	return n, err
}

// unpack calls add for each regular file in an archive. Links, devices
// and paths that leave the archive are skipped.
func (c *NodeCall) unpack(ctx context.Context, ref BinaryRef, add func(name string, r io.Reader) error) error {
	rc, f, err := c.OpenFile(ctx, ref)
	if err != nil {
		return err
	}
	defer rc.Close()
	br := bufio.NewReaderSize(rc, 1024)
	head, _ := br.Peek(512)
	kind := archiveKind(f.FileName, f.MimeType, head)
	var expanded int64
	limit := max(f.Size*maxExpandRatio, 1<<20)
	guard := func(r io.Reader) io.Reader { return ratioReader{r: r, n: &expanded, max: limit, size: f.Size} }
	skipped := 0
	defer func() {
		if skipped > 0 {
			c.Logf("skipped %d links or unsafe paths in %s", skipped, nameOr(f.FileName))
		}
	}()
	switch kind {
	case "zip":
		tmpDir := filepath.Join(c.r.m.binaryDir(), "tmp")
		if err := os.MkdirAll(tmpDir, 0700); err != nil {
			return err
		}
		tmp, err := os.CreateTemp(tmpDir, "z-*")
		if err != nil {
			return err
		}
		defer func() { tmp.Close(); os.Remove(tmp.Name()) }()
		n, err := io.Copy(tmp, br)
		if err != nil {
			return err
		}
		z, err := zip.NewReader(tmp, n)
		if err != nil {
			return errors.New("it is not a valid ZIP archive")
		}
		if len(z.File) > maxArchiveEntries {
			return fmt.Errorf("the archive has over %d entries", maxArchiveEntries)
		}
		for _, e := range z.File {
			mode := e.Mode()
			if e.FileInfo().IsDir() {
				continue
			}
			name := entryPath(e.Name)
			if name == "" || !mode.IsRegular() {
				skipped++
				continue
			}
			r, err := e.Open()
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			err = add(name, guard(r))
			r.Close()
			if err != nil {
				return err
			}
		}
		return nil
	case "gzip":
		zr, err := gzip.NewReader(br)
		if err != nil {
			return errors.New("it is not a valid gzip file")
		}
		defer zr.Close()
		name := zr.Name
		if name == "" {
			name = strings.TrimSuffix(strings.TrimSuffix(f.FileName, ".gz"), ".GZ")
		}
		if name = entryPath(path.Base(name)); name == "" {
			name = "file"
		}
		return add(name, guard(zr))
	case "tar", "tgz":
		var r io.Reader = br
		if kind == "tgz" {
			zr, err := gzip.NewReader(br)
			if err != nil {
				return errors.New("it is not a valid tar.gz archive")
			}
			defer zr.Close()
			r = zr
		}
		tr := tar.NewReader(guard(r))
		entries := 0
		for {
			h, err := tr.Next()
			if err == io.EOF {
				return nil
			}
			if err != nil {
				if errors.Is(err, ErrBinaryLimit) {
					return err
				}
				return errors.New("it is not a valid tar archive")
			}
			if entries++; entries > maxArchiveEntries {
				return fmt.Errorf("the archive has over %d entries", maxArchiveEntries)
			}
			if h.Typeflag == tar.TypeDir {
				continue
			}
			name := entryPath(h.Name)
			if name == "" || (h.Typeflag != tar.TypeReg) {
				skipped++
				continue
			}
			if err := add(name, tr); err != nil {
				return err
			}
		}
	}
	return errors.New("it is not a ZIP, gzip, tar or tar.gz archive")
}
