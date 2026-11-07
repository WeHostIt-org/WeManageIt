package flows

import "strings"

// The n8n importer's SSH, FTP and Git nodes. n8n keeps the host in the
// SSH or FTP credential, which an export does not carry, so the imported
// node asks for it; credentials are never imported.

func init() {
	RegisterN8nImport("ssh", "core.ssh", checked(importSSH))
	RegisterN8nImport("ftp", "core.sftp", checked(importFTP))
	RegisterN8nImport("git", "core.git", checked(importGit))
}

const hostNote = "Set the host and choose an SSH Credential: n8n kept them in its credential"

func importSSH(c *N8nNode) map[string]any {
	resource, op := c.String("resource", "command"), c.String("operation", "execute")
	if resource == "file" {
		c.Become("core.sftp")
		p := map[string]any{"host": "", "path": c.Param("path"), "binaryProperty": c.String("binaryPropertyName", "data")}
		switch op {
		case "download":
			p["operation"] = "download"
		case "upload":
			// n8n uploads into a folder, under the item's file name or the
			// one given.
			p["operation"] = "upload"
			name := optionString(c, "fileName", "")
			if name == "" {
				c.Note("Add the file name to the path: n8n used the item's own file name.")
			}
			p["path"] = strings.TrimRight(c.String("path", ""), "/") + "/" + name
		default:
			c.Unconverted("The SSH file operation %q has no SFTP counterpart.", op)
			return nil
		}
		c.Note(hostNote + ".")
		return p
	}
	if op != "execute" {
		c.Unconverted("The SSH operation %q is not supported.", op)
		return nil
	}
	p := map[string]any{"host": "", "command": c.Param("command")}
	if cwd := c.String("cwd", "/"); cwd != "" && cwd != "/" {
		p["cwd"] = cwd
	}
	c.Note(hostNote + ". Commands ask for an Approval unless the SSH Credential runs unattended.")
	return p
}

func importFTP(c *N8nNode) map[string]any {
	if c.String("protocol", "ftp") != "sftp" {
		c.Note("FTP is not supported; this node uses SFTP, so the server must offer it.")
	}
	op := c.String("operation", "download")
	p := map[string]any{"host": "", "operation": op, "path": c.Param("path")}
	switch op {
	case "download":
		p["binaryProperty"] = c.String("binaryPropertyName", "data")
	case "upload":
		if !c.Bool("binaryData", true) {
			c.Unconverted("Uploading text from a parameter is not supported; turn it into a file first with Convert to File.")
			return nil
		}
		p["binaryProperty"] = c.String("binaryPropertyName", "data")
	case "list":
		p["recursive"] = c.Bool("recursive", false)
	case "delete":
		p["recursive"] = optionBool(c, "folder") && optionBool(c, "recursive")
	case "rename":
		p["path"], p["newPath"] = c.Param("oldPath"), c.Param("newPath")
		p["createDirectories"] = optionBool(c, "createDirectories")
	default:
		c.Unconverted("The FTP operation %q is not supported.", op)
		return nil
	}
	c.Note(hostNote + ".")
	return p
}

func importGit(c *N8nNode) map[string]any {
	op := c.String("operation", "log")
	local := "The n8n Git node works on a folder on the n8n server; this node fetches the repository on each run"
	switch op {
	case "clone":
		c.Note("%s. Choose a Credential for a private repository.", local)
		return map[string]any{"operation": "clone", "repository": c.Param("sourceRepository")}
	case "pull", "fetch":
		c.Note("%s: give the repository address, and a Credential for a private one.", local)
		return map[string]any{"operation": "clone", "repository": "", "branch": optionString(c, "branch", "main")}
	case "commit", "add", "push":
		c.Note("%s. Commit and Push writes items' files in one commit: give the repository, each item's file path, and the message; join the add, commit and push nodes into this one.", local)
		return map[string]any{"operation": "commit", "repository": "", "message": c.Param("message"),
			"filePath": "{{ $json.path }}", "branch": optionString(c, "branch", "main")}
	}
	c.Unconverted("The Git operation %q is not supported: Git reads and commits files, without a local working copy.", op)
	return nil
}

// optionString and optionBool read n8n's options collection.
func optionString(c *N8nNode, name, def string) string {
	if s, ok := n8nValue(c.Object("options")[name]).(string); ok && s != "" {
		return s
	}
	return def
}

func optionBool(c *N8nNode, name string) bool {
	b, _ := c.Object("options")[name].(bool)
	return b
}
