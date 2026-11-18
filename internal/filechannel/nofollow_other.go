//go:build !unix

package filechannel

// Part files are opened through hostinfo.OpenPart: os.Root adds O_NOFOLLOW
// itself and still follows a link that stays inside the root, so passing
// it here protected nothing. A new part is created with O_EXCL, which never
// follows a link.
