//go:build !unix

package filechannel

// noFollow is not available here; part files are checked with Lstat first.
const noFollow = 0
