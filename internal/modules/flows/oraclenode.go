package flows

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"time"

	goora "github.com/sijms/go-ora/v2"
)

// The Oracle Database node runs SQL or PL/SQL on an oracledb Connection
// Resource with go-ora, a pure-Go driver: values are bound as parameters
// (:1, :2 …), as the Database node binds them, and rows become items.

func init() {
	registerNode(oracleNode{})
	protocolTypes["core.oracle"] = true
}

type oracleNode struct{}

func (oracleNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.oracle", Version: 1, Title: "Oracle Database", Group: "core", Mode: "once", Icon: "database", Docs: "flow-nodes/oracle-database.md",
		Description: "Runs SQL or PL/SQL on an Oracle Database Connection Resource, with values bound as parameters. Rows become items.",
		Credentials: []CredentialSlot{{Name: "credential", Label: "Database", Types: []string{"oracledb"}, Required: true}},
		Parameters: []ParamSpec{
			{Name: "query", Label: "Query", Type: "code", Required: true,
				Description: "SQL or a PL/SQL block, never an expression. Mark values with :1, :2 … and give them under Query parameters."},
			{Name: "queryParameters", Label: "Query parameters", Type: "list",
				Description: "Bound to the query's placeholders in order. Each can be an expression, such as {{ $json.id }}.",
				Fields:      []ParamSpec{{Name: "value", Label: "Value", Type: "string"}}},
			{Name: "queryMode", Label: "Run the query", Type: "options", Options: []string{"once", "perItem"}, Default: "once",
				Choices: []Choice{{Value: "once", Label: "Once, with the first item"}, {Value: "perItem", Label: "Once for each item"}}},
			{Name: "transaction", Label: "One transaction", Type: "boolean", Default: true,
				Description: "Run all of this node run's statements in one transaction, rolled back if one fails."},
			{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Default: defaultDBTimeout, Description: "For the whole node run, up to 300.", Advanced: true},
		}}
}

func (oracleNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }

func (oracleNode) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "queryMode", []string{"once", "perItem"}, problem)
	if credentialRef(n, "credential") == "" {
		problem("choose the database")
	}
	if t, ok := n.Parameters["timeout"].(float64); ok && (t < 1 || t > maxDBTimeout) {
		problem("a timeout is 1 to %d seconds", maxDBTimeout)
	}
	switch q := paramString(n, "query"); {
	case strings.TrimSpace(q) == "":
		problem("write the query")
	case strings.Contains(q, "{{"):
		problem("the query is SQL, not an expression: give values under Query parameters")
	}
}

// plsqlBlock is a PL/SQL block, which keeps its final semicolon.
var plsqlBlock = regexp.MustCompile(`(?i)^(BEGIN|DECLARE|CREATE\s+(OR\s+REPLACE\s+)?(FUNCTION|PROCEDURE|PACKAGE|TRIGGER|TYPE))\b`)

// oracleSQL drops the final semicolon of a SQL statement, which Oracle
// refuses (ORA-00933); a PL/SQL block keeps it.
func oracleSQL(q string) string {
	q = strings.TrimSpace(q)
	if plsqlBlock.MatchString(stripSQLComments(q)) {
		return q
	}
	return strings.TrimSpace(strings.TrimSuffix(q, ";"))
}

// oracleURL is the go-ora connection URL of a resource.
func oracleURL(p *protoRes) (string, error) {
	host, port, err := p.address(1521)
	if err != nil {
		return "", err
	}
	service := p.text("service")
	if service == "" {
		return "", fmt.Errorf("resource %s names no service", p.Name)
	}
	if p.text("user") == "" {
		return "", fmt.Errorf("resource %s names no user", p.Name)
	}
	opts := map[string]string{"PROGRAM": "WeManageIt Flows", "CONNECTION TIMEOUT": "30"}
	if p.flag("tls") {
		opts["SSL"], opts["SSL VERIFY"] = "true", "true"
	}
	return goora.BuildUrl(host, port, service, p.text("user"), p.text("password"), opts), nil
}

func (oracleNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	n := c.Node
	timeout := timeoutParam(n, defaultDBTimeout, maxDBTimeout)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	p, err := c.openProto(ctx, "oracledb")
	if err != nil {
		return nil, err
	}
	u, err := oracleURL(p)
	if err != nil {
		return nil, err
	}
	c.r.addSecret(u)
	p.secrets = append(p.secrets, u)
	host, _, _ := p.address(1521)
	conn := goora.NewConnector(u).(*goora.OracleConnector)
	conn.Dialer(p.c.r.egressDialer(ctx, host, p.AdminSaved, min(timeout, 30*time.Second)))
	if p.flag("tls") {
		conn.WithTLSConfig(p.tls(host))
	}
	db := sql.OpenDB(conn)
	db.SetMaxOpenConns(1)
	defer db.Close()
	sc, err := db.Conn(ctx)
	if err != nil {
		return nil, p.scrub(fmt.Errorf("could not connect to %s: %w", p.Name, err))
	}
	defer sc.Close()
	x := &sqlRunner{q: sc, prepare: oracleSQL}
	var tx *sql.Tx
	if boolParam(n, "transaction", true) {
		if tx, err = sc.BeginTx(ctx, nil); err != nil {
			return nil, p.scrub(err)
		}
		x.q = tx
	}
	// The Database node's query runner, with Oracle's SQL.
	out, write, err := c.databaseOperation(ctx, sqlDialect("oracle"), "executeQuery", x)
	if tx != nil {
		if err != nil {
			_ = tx.Rollback()
		} else if err = tx.Commit(); err != nil {
			err = fmt.Errorf("could not commit: %w", err)
		}
	}
	err = p.scrub(err)
	if write {
		c.r.changed(ctx, c, "oracle.executeQuery", p.ID, err, map[string]any{"resource": p.Name, "statements": x.statements,
			"affectedRows": x.affected, "transaction": tx != nil})
	}
	if err != nil {
		return nil, err
	}
	c.Logf("%d statement(s) on %s: %d row(s) read, %d changed", x.statements, p.Name, x.rows, x.affected)
	return one(out), nil
}
