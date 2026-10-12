package triggers

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pglogrepl"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/jackc/pgx/v5/pgtype"
)

var pgName = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

// slotName is the trigger's replication slot.
func slotName(t Trigger) string {
	if s := str(t.Config, "slot"); s != "" {
		return s
	}
	return "wmi_" + strings.ReplaceAll(t.ID, "-", "")
}

// replicationURL opens a connection string for logical replication.
func replicationURL(secret string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(secret))
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return "", errors.New("the secret holds a postgres:// connection string")
	}
	q := u.Query()
	q.Set("replication", "database")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// postgresListener streams row changes of a publication's tables from a
// replication slot it creates (pgoutput), and confirms each transaction
// once its runs are queued, so none is lost or repeated across restarts.
// With tables set, a missing publication is created for them.
func postgresListener(m *Module, ctx context.Context, t Trigger) error {
	secret, err := m.secret(ctx, t)
	if err != nil {
		return err
	}
	address, err := replicationURL(secret)
	if err != nil {
		return err
	}
	publication, slot := str(t.Config, "publication"), slotName(t)
	if !pgName.MatchString(publication) || !pgName.MatchString(slot) {
		return errors.New("name the publication and slot with lowercase letters, digits and underscores")
	}
	conn, err := pgconn.Connect(ctx, address)
	if err != nil {
		return fmt.Errorf("could not connect: %w", err)
	}
	defer conn.Close(context.WithoutCancel(ctx))
	exists := func(query string) (bool, error) {
		res, err := conn.Exec(ctx, query).ReadAll()
		if err != nil {
			return false, err
		}
		return len(res) > 0 && len(res[0].Rows) > 0, nil
	}
	ok, err := exists(`SELECT 1 FROM pg_publication WHERE pubname='` + publication + `'`)
	if err != nil {
		return err
	}
	if !ok {
		tables := list(t.Config, "tables")
		if len(tables) == 0 {
			return fmt.Errorf("create the publication: CREATE PUBLICATION %s FOR TABLE …", publication)
		}
		names := []string{}
		for _, table := range tables {
			names = append(names, pgx.Identifier(strings.Split(table, ".")).Sanitize())
		}
		if _, err = conn.Exec(ctx, `CREATE PUBLICATION `+publication+` FOR TABLE `+strings.Join(names, ",")).ReadAll(); err != nil {
			return fmt.Errorf("could not create the publication: %w", err)
		}
	}
	if ok, err = exists(`SELECT 1 FROM pg_replication_slots WHERE slot_name='` + slot + `'`); err != nil {
		return err
	}
	if !ok {
		if _, err = pglogrepl.CreateReplicationSlot(ctx, conn, slot, "pgoutput", pglogrepl.CreateReplicationSlotOptions{Mode: pglogrepl.LogicalReplication}); err != nil {
			return fmt.Errorf("could not create the replication slot: %w", err)
		}
	}
	err = pglogrepl.StartReplication(ctx, conn, slot, 0, pglogrepl.StartReplicationOptions{
		PluginArgs: []string{"proto_version '1'", "publication_names '" + publication + "'"}})
	if err != nil {
		return fmt.Errorf("could not start replication: %w", err)
	}
	types := pgtype.NewMap()
	relations := map[uint32]*pglogrepl.RelationMessage{}
	var confirmed pglogrepl.LSN
	var pending []map[string]any
	tuple := func(rel *pglogrepl.RelationMessage, data *pglogrepl.TupleData) map[string]any {
		if data == nil {
			return nil
		}
		row := map[string]any{}
		for i, col := range data.Columns {
			if i >= len(rel.Columns) {
				break
			}
			name := rel.Columns[i].Name
			switch col.DataType {
			case 'n':
				row[name] = nil
			case 't':
				if dt, ok := types.TypeForOID(rel.Columns[i].DataType); ok {
					if v, err := dt.Codec.DecodeValue(types, rel.Columns[i].DataType, pgtype.TextFormatCode, col.Data); err == nil {
						row[name] = v
						continue
					}
				}
				row[name] = string(col.Data)
			}
		}
		return row
	}
	change := func(op string, id uint32, row, old *pglogrepl.TupleData) {
		rel := relations[id]
		if rel == nil {
			return
		}
		pending = append(pending, map[string]any{"operation": op, "schema": rel.Namespace, "table": rel.RelationName,
			"row": tuple(rel, row), "old": tuple(rel, old)})
	}
	standby := time.Now().Add(10 * time.Second)
	for {
		if time.Now().After(standby) {
			if err := pglogrepl.SendStandbyStatusUpdate(ctx, conn, pglogrepl.StandbyStatusUpdate{WALWritePosition: confirmed}); err != nil {
				return err
			}
			standby = time.Now().Add(10 * time.Second)
		}
		c, cancel := context.WithDeadline(ctx, standby)
		raw, err := conn.ReceiveMessage(c)
		cancel()
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			if pgconn.Timeout(err) {
				continue
			}
			return err
		}
		if e, ok := raw.(*pgproto3.ErrorResponse); ok {
			return fmt.Errorf("replication: %s", e.Message)
		}
		msg, ok := raw.(*pgproto3.CopyData)
		if !ok || len(msg.Data) == 0 {
			continue
		}
		switch msg.Data[0] {
		case pglogrepl.PrimaryKeepaliveMessageByteID:
			pkm, err := pglogrepl.ParsePrimaryKeepaliveMessage(msg.Data[1:])
			if err != nil {
				return err
			}
			if pkm.ReplyRequested {
				standby = time.Time{}
			}
		case pglogrepl.XLogDataByteID:
			xld, err := pglogrepl.ParseXLogData(msg.Data[1:])
			if err != nil {
				return err
			}
			logical, err := pglogrepl.Parse(xld.WALData)
			if err != nil {
				return err
			}
			switch lm := logical.(type) {
			case *pglogrepl.RelationMessage:
				relations[lm.RelationID] = lm
			case *pglogrepl.BeginMessage:
				pending = nil
			case *pglogrepl.InsertMessage:
				change("insert", lm.RelationID, lm.Tuple, nil)
			case *pglogrepl.UpdateMessage:
				change("update", lm.RelationID, lm.NewTuple, lm.OldTuple)
			case *pglogrepl.DeleteMessage:
				change("delete", lm.RelationID, nil, lm.OldTuple)
			case *pglogrepl.TruncateMessage:
				for _, id := range lm.RelationIDs {
					change("truncate", id, nil, nil)
				}
			case *pglogrepl.CommitMessage:
				for _, ev := range pending {
					ev["lsn"] = lm.CommitLSN.String()
					ev["committedAt"] = lm.CommitTime.UTC().Format(time.RFC3339Nano)
					if err := m.emit(ctx, t, ev); err != nil {
						// Unconfirmed, the transaction is sent again.
						return fmt.Errorf("could not start a run: %w", err)
					}
				}
				pending = nil
				confirmed = lm.TransactionEndLSN
				standby = time.Time{}
			}
		}
	}
}

// dropSlot removes a deleted trigger's replication slot, so the database
// does not keep WAL for it.
func (m *Module) dropSlot(t Trigger) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	secret, err := m.secret(ctx, t)
	if err != nil {
		return
	}
	address, err := replicationURL(secret)
	if err != nil {
		return
	}
	address = strings.Replace(address, "replication=database", "", 1)
	slot := slotName(t)
	// The listener stops within the supervisor's next pass.
	for i := 0; i < 10; i++ {
		conn, err := pgconn.Connect(ctx, address)
		if err == nil {
			_, err = conn.Exec(ctx, `SELECT pg_drop_replication_slot(slot_name) FROM pg_replication_slots WHERE slot_name='`+slot+`'`).ReadAll()
			conn.Close(ctx)
			if err == nil {
				return
			}
		}
		if !sleep(ctx, 2*time.Second) {
			return
		}
	}
}

func init() { listeners["postgres"] = postgresListener }
