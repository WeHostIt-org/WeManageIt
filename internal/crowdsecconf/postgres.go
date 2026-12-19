package crowdsecconf

import (
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// PostgresTarget names the PostgreSQL database a config.yaml points the
// Local API at, as user@host:port/database, without the password; ok is
// false when it does not use PostgreSQL. A restore goes only into the
// database its backup was taken from.
func PostgresTarget(config []byte) (target string, ok bool) {
	var doc struct {
		DB struct {
			Type   string `yaml:"type"`
			User   string `yaml:"user"`
			DBName string `yaml:"db_name"`
			Host   string `yaml:"host"`
			Port   any    `yaml:"port"`
		} `yaml:"db_config"`
	}
	if yaml.Unmarshal(config, &doc) != nil {
		return "", false
	}
	switch strings.ToLower(doc.DB.Type) {
	case "postgres", "postgresql", "pgx":
	default:
		return "", false
	}
	host, port := doc.DB.Host, "5432"
	if host == "" {
		host = "localhost"
	}
	switch p := doc.DB.Port.(type) {
	case int:
		port = strconv.Itoa(p)
	case string:
		if p != "" {
			port = p
		}
	}
	return doc.DB.User + "@" + host + ":" + port + "/" + doc.DB.DBName, true
}
