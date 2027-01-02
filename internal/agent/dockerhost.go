package agent

import "strings"

// pipe reports whether a Docker address is a Windows named pipe.
func pipe(socket string) bool { return strings.HasPrefix(socket, `\\.\pipe\`) }

// dockerHost is Docker's address as its own tools take it: a socket, or on
// Windows a named pipe (npipe:////./pipe/docker_engine).
func (c *Client) dockerHost() string {
	if pipe(c.config.Socket) {
		return "npipe://" + strings.ReplaceAll(c.config.Socket, `\`, "/")
	}
	return "unix://" + c.config.Socket
}
