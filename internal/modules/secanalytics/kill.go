package secanalytics

import (
	"context"
	"sync"

	"github.com/jackc/pgx/v5"
)

// The kill switches of file integrity monitoring and configuration
// assessment, as the Kill Switches page uses them (docs/KILL-SWITCHES.md).

// running counts the Servers in m being read now.
func running(m *sync.Map) int {
	n := 0
	m.Range(func(any, any) bool { n++; return true })
	return n
}

// FIMStopped says whether file integrity scans are stopped, and
// FIMScanning counts those running.
func (m *Module) FIMStopped(ctx context.Context) (bool, error) {
	s, err := readFIMSettings(ctx, m.DB)
	return s.Stopped, err
}

func (m *Module) FIMScanning(context.Context) (int, error) { return running(&m.scanning), nil }

// SetFIMStoppedTx stops or allows file integrity scans in tx.
func (m *Module) SetFIMStoppedTx(ctx context.Context, tx pgx.Tx, stop bool) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.fim.settings'))`); err != nil {
		return err
	}
	s, err := readFIMSettings(ctx, tx)
	if err != nil {
		return err
	}
	s.Stopped = stop
	s.Version++
	_, err = tx.Exec(ctx, `INSERT INTO settings(key,value) VALUES('fim',$1) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, mustJSON(s))
	return err
}

// AssessStopped says whether assessments are stopped, and Assessing counts
// those running.
func (m *Module) AssessStopped(ctx context.Context) (bool, error) {
	s, err := readAssessSettings(ctx, m.DB)
	return s.Stopped, err
}

func (m *Module) Assessing(context.Context) (int, error) { return running(&m.assessing), nil }

// SetAssessStoppedTx stops or allows assessments in tx.
func (m *Module) SetAssessStoppedTx(ctx context.Context, tx pgx.Tx, stop bool) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.assess.settings'))`); err != nil {
		return err
	}
	s, err := readAssessSettings(ctx, tx)
	if err != nil {
		return err
	}
	s.Stopped = stop
	s.Version++
	_, err = tx.Exec(ctx, `INSERT INTO settings(key,value) VALUES('assessments',$1) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, mustJSON(s))
	return err
}
