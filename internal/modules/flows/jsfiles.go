package flows

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"
)

// Code (JavaScript) reads the files of its items and makes new ones:
//
//	$binary.text("data"), $binary.json("data"), $binary.base64("data")
//	$files.write("report.csv", text, "text/csv")           // a file reference
//	$files.write("logo.png", b64, "image/png", "base64")
//
// $binary also lists the item's files, by name. Reads go through Core by
// the run's own items, not the script's copy, so a script can only read
// its items' files; items it returns may only carry files its input had
// or $files.write made.

const binaryHelper = `var __binaryFor = function (i) {
	var src = (__all[i] && __all[i].binary) || {}, b = {};
	for (var k in src) b[k] = src[k];
	var read = function (mode) { return function (name) { return __binRead(i, name === undefined ? "data" : String(name), mode); }; };
	Object.defineProperty(b, "text", {value: read("text")});
	Object.defineProperty(b, "base64", {value: read("base64")});
	Object.defineProperty(b, "json", {value: function (name) { return JSON.parse(__binRead(i, name === undefined ? "data" : String(name), "text")); }});
	return b;
};
var $files = {write: function (name, content, mimeType, encoding) {
	return __fileWrite(String(name), String(content), mimeType === undefined ? "" : String(mimeType), encoding === undefined ? "text" : String(encoding));
}};`

// scriptFiles is what a Code run's file helpers use.
type scriptFiles struct {
	c     *NodeCall
	ctx   context.Context
	items []Item
	mu    sync.Mutex
	// allowed are the files returned items may carry.
	allowed map[string]BinaryRef
}

func (c *NodeCall) scriptFiles(ctx context.Context, items []Item) *scriptFiles {
	f := &scriptFiles{c: c, ctx: ctx, items: items, allowed: map[string]BinaryRef{}}
	for _, it := range items {
		for _, b := range it.Binary {
			f.allowed[b.ID] = b
		}
	}
	return f
}

func (f *scriptFiles) natives() map[string]any {
	return map[string]any{"__binRead": f.read, "__fileWrite": f.write}
}

func (f *scriptFiles) read(i int, name, mode string) (string, error) {
	if i < 0 || i >= len(f.items) {
		return "", errors.New("there is no such item")
	}
	ref, err := itemFile(f.items[i], i, name)
	if err != nil {
		return "", err
	}
	b, err := f.c.ReadFile(f.ctx, ref, maxParseBytes)
	if err != nil {
		return "", err
	}
	if mode == "base64" {
		return base64.StdEncoding.EncodeToString(b), nil
	}
	if !utf8.Valid(b) {
		return strings.ToValidUTF8(string(b), "�"), nil
	}
	return string(b), nil
}

func (f *scriptFiles) write(name, content, mimeType, encoding string) (map[string]any, error) {
	data := []byte(content)
	switch encoding {
	case "text":
	case "base64":
		var err error
		if data, err = base64.StdEncoding.DecodeString(strings.TrimSpace(content)); err != nil {
			return nil, errors.New("$files.write: the content is not base64")
		}
	default:
		return nil, fmt.Errorf("$files.write: the encoding is text or base64, not %q", encoding)
	}
	if mimeType == "" {
		mimeType = mimeTypeOf(name, data[:min(len(data), 512)])
	}
	ref, err := f.c.WriteFile(f.ctx, strings.NewReader(string(data)), name, mimeType)
	if err != nil {
		return nil, fmt.Errorf("$files.write: %w", err)
	}
	f.mu.Lock()
	f.allowed[ref.ID] = ref
	f.mu.Unlock()
	return map[string]any{"id": ref.ID, "mimeType": ref.MimeType, "fileName": ref.FileName, "size": ref.Size}, nil
}

// check refuses returned items with files the script may not hand on, and
// fills in their details from the store's.
func (f *scriptFiles) check(items []Item) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k := range items {
		for name, b := range items[k].Binary {
			ref, ok := f.allowed[b.ID]
			if !ok {
				return fmt.Errorf("the file %q is not one of the items' files or one $files.write made", name)
			}
			items[k].Binary[name] = ref
		}
	}
	return nil
}
