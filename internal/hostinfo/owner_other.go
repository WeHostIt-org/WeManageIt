//go:build !unix

package hostinfo

import (
	"io/fs"
	"os"
)

func keepOwner(*os.Root, string, fs.FileInfo) {}
