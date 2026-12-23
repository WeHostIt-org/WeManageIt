package addons

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
	"wemanageit/internal/secretref"
)

// The OpenBao add-on's lifecycle (docs/design/openbao.md). Before the
// deploy Core makes a self-signed TLS certificate for the address it uses
// and a snapshot token ID. Initialise (once, from the add-on page) creates
// five unseal keys with a threshold of three, the secret/ KV store, the
// AppRole Core reads with and the snapshot token; the root token is then
// revoked. Core keeps the unseal keys sealed with its master key, unseals
// the add-on whenever it finds it sealed, and registers it as the managed,
// default secret backend that bao:// references read. The keys are shown
// once, as the recovery kit.
//
// An installation is keyed by its server and Compose project, not by the
// deployment: reinstalling with the same name reuses the data volume, so
// it reuses the keys, certificate and token too.

const schemaOpenBao = `
CREATE TABLE openbao_installations(environment_id uuid NOT NULL,project text NOT NULL,deployment text NOT NULL DEFAULT '',address text NOT NULL,
 cert text NOT NULL,tls_key text NOT NULL,snapshot_token text NOT NULL,unseal text NOT NULL DEFAULT '',initialized_at timestamptz,
 initialized_by text NOT NULL DEFAULT '',state text NOT NULL DEFAULT '',unsealed_at timestamptz,PRIMARY KEY(environment_id,project));
INSERT INTO module_migrations VALUES('addons',1);`

// Migrate creates the add-ons module's tables.
func Migrate(ctx context.Context, db interface {
	Begin(context.Context) (pgx.Tx, error)
}) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.addons.schema'))`); err != nil {
		return err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='addons' AND version=1)`).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schemaOpenBao); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// Unseal key shares and threshold for Initialise.
const (
	baoShares    = 5
	baoThreshold = 3
)

// baoPolicies are the policies Initialise writes: Core reads, writes and
// deletes secrets and lists their names; the snapshot token takes raft snapshots.
var baoPolicies = map[string]string{
	"wmi-core": `path "secret/data/*" { capabilities = ["create", "read", "update", "delete"] }
path "secret/metadata/*" { capabilities = ["list", "read"] }
path "secret/metadata" { capabilities = ["list"] }
`,
	"wmi-snapshot": `path "sys/storage/raft/snapshot" { capabilities = ["read"] }
`,
}

// BaoStatus is an OpenBao installation as its add-on page shows it.
type BaoStatus struct {
	Installation string `json:"installation"`
	Address      string `json:"address"`
	// State is unreachable, uninitialized, sealed or unsealed.
	State       string `json:"state"`
	Detail      string `json:"detail,omitempty"`
	Version     string `json:"version,omitempty"`
	Initialized bool   `json:"initialized"`
	Sealed      bool   `json:"sealed"`
	// Progress of a manual unseal: shares given of Threshold.
	Progress  int `json:"progress"`
	Threshold int `json:"threshold"`
	Shares    int `json:"shares"`
	// CoreHoldsKeys is set once Core initialised it and keeps its keys.
	CoreHoldsKeys bool       `json:"coreHoldsKeys"`
	InitializedAt *time.Time `json:"initializedAt"`
	InitializedBy string     `json:"initializedBy"`
	UnsealedAt    *time.Time `json:"unsealedAt"`
	// Backend is the secret backend Core registered for it.
	Backend *BaoBackend `json:"backend"`
	// Snapshot is what a backup policy's container source needs.
	Snapshot BaoSnapshot `json:"snapshot"`
}

// BaoBackend is the managed secret backend.
type BaoBackend struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Default    bool   `json:"default"`
	Workspaces int    `json:"workspaces"`
}

// BaoSnapshot is the container source that backs up raft snapshots.
type BaoSnapshot struct {
	EnvironmentID string   `json:"environmentId"`
	Container     string   `json:"container"`
	PreExec       []string `json:"preExec"`
	Path          string   `json:"path"`
}

// BaoInit is Initialise's answer: the recovery kit, shown this once.
type BaoInit struct {
	RecoveryKit []string  `json:"recoveryKit"`
	Threshold   int       `json:"threshold"`
	Status      BaoStatus `json:"status"`
	// Warning says what failed after OpenBao was initialised: the kit is
	// then the only copy of the keys, or setup must be finished by hand.
	Warning string `json:"warning,omitempty"`
}

// BaoShare is one unseal key share an administrator enters; none asks
// Core to unseal with the keys it holds.
type BaoShare struct {
	Share string `json:"share"`
}

// The unseal keys, the snapshot token and Core's AppRole secret ID are
// request or response values: the audit trail never shows them.
var (
	_ = platform.AuditSecrets("POST /api/addons/openbao/installations/{installation}/unseal", "share")
	_ = platform.AuditSecrets("POST /api/addons/openbao/installations/{installation}/init", "recoveryKit.*")
)

type baoRow struct {
	EnvironmentID, Project, Deployment, Address, Cert string
	sealedKey, sealedToken, sealedUnseal              string
	InitializedAt, UnsealedAt                         *time.Time
	InitializedBy, State                              string
}

const baoColumns = `environment_id::text,project,deployment,address,cert,tls_key,snapshot_token,unseal,initialized_at,unsealed_at,initialized_by,state`

func scanBao(row pgx.Row) (baoRow, error) {
	var b baoRow
	err := row.Scan(&b.EnvironmentID, &b.Project, &b.Deployment, &b.Address, &b.Cert, &b.sealedKey, &b.sealedToken, &b.sealedUnseal, &b.InitializedAt, &b.UnsealedAt, &b.InitializedBy, &b.State)
	return b, err
}

// key is the installation's managed-backend key and audit resource.
func (b baoRow) key() string { return b.EnvironmentID + "/" + b.Project }

// client reaches the installation, trusting only its certificate.
func (m *Module) baoClient(b baoRow) (*secretref.Client, error) {
	return secretref.NewClient(secretref.Backend{Name: b.Project, Address: b.Address, CACert: b.Cert, Managed: b.key()}, m.BaoClient)
}

// baoCertificate makes a self-signed certificate (its own authority, which
// Core pins) for host, 127.0.0.1 and localhost, valid for ten years.
func baoCertificate(host string) (string, string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	t := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "WeManageIt OpenBao " + host, Organization: []string{"WeManageIt"}},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(10, 0, 0), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, DNSNames: []string{"localhost"}}
	if ip := net.ParseIP(host); ip != nil {
		if !ip.Equal(net.IPv4(127, 0, 0, 1)) {
			t.IPAddresses = append(t.IPAddresses, ip)
		}
	} else if host != "localhost" {
		t.DNSNames = append(t.DNSNames, host)
	}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &key.PublicKey, key)
	if err != nil {
		return "", "", err
	}
	raw, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return "", "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: raw})), nil
}

// covers reports whether a certificate is valid for host.
func covers(certPEM, host string) bool {
	block, _ := pem.Decode([]byte(certPEM))
	if block == nil {
		return false
	}
	c, err := x509.ParseCertificate(block.Bytes)
	return err == nil && c.VerifyHostname(host) == nil && time.Now().Before(c.NotAfter.AddDate(0, -1, 0))
}

// baoPrepare fills the parameters Core manages before an install: the TLS
// certificate and key for the address Core uses, and the snapshot token
// ID, reusing what an earlier install with the same name kept.
func (m *Module) baoPrepare(ctx context.Context, a Addon, environmentID, project string, values map[string]string) error {
	if m.Vault == nil {
		return errors.New("OpenBao needs Core's master key")
	}
	def := func(name string) string {
		if v := strings.TrimSpace(values[name]); v != "" {
			return v
		}
		for _, p := range a.Parameters {
			if p.Name == name {
				return p.Default
			}
		}
		return ""
	}
	host, port := def("ADDRESS"), def("PORT")
	if host == "" || strings.ContainsAny(host, "/:@ \"'$\\") && net.ParseIP(host) == nil {
		return errors.New("Address Core uses: give an IP address or a host name")
	}
	address := "https://" + net.JoinHostPort(host, port)
	old, err := scanBao(m.DB.QueryRow(ctx, `SELECT `+baoColumns+` FROM openbao_installations WHERE environment_id::text=$1 AND project=$2`, environmentID, project))
	exists := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return errors.New("Could not read the OpenBao installation")
	}
	cert, sealedKey, sealedToken := old.Cert, old.sealedKey, old.sealedToken
	if !exists || !covers(cert, host) {
		var key string
		if cert, key, err = baoCertificate(host); err != nil {
			return errors.New("Could not make the OpenBao certificate")
		}
		sealedKey = m.Vault.Seal(key)
	}
	if !exists {
		sealedToken = m.Vault.Seal(values["SNAPSHOT_TOKEN"])
	}
	key, err := m.Vault.Open(sealedKey)
	if err != nil {
		return errors.New("Could not decrypt the OpenBao TLS key")
	}
	token, err := m.Vault.Open(sealedToken)
	if err != nil {
		return errors.New("Could not decrypt the OpenBao snapshot token")
	}
	values["TLS_CERT"], values["TLS_KEY"], values["SNAPSHOT_TOKEN"] = cert, key, token
	_, err = m.DB.Exec(ctx, `INSERT INTO openbao_installations(environment_id,project,address,cert,tls_key,snapshot_token) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(environment_id,project) DO UPDATE SET address=$3,cert=$4,tls_key=$5`, environmentID, project, address, cert, sealedKey, sealedToken)
	if err != nil {
		return errors.New("Could not save the OpenBao installation")
	}
	return nil
}

// baoDeployed links the installation to its deployment, and the managed
// backend (kept from an earlier install) to its new address.
func (m *Module) baoDeployed(ctx context.Context, environmentID, project, deployment string) {
	_, _ = m.DB.Exec(ctx, `UPDATE openbao_installations SET deployment=$3 WHERE environment_id::text=$1 AND project=$2`, environmentID, project, deployment)
	b, err := m.baoByDeployment(ctx, deployment)
	if err == nil && b.sealedUnseal != "" {
		_, _ = m.DB.Exec(ctx, `UPDATE secret_backends SET config=config||jsonb_build_object('address',$2::text,'caCert',$3::text),version=version+1,updated_at=now()
 WHERE managed=$1`, b.key(), b.Address, b.Cert)
		_ = live.Publish(ctx, m.DB, "/secret-backends")
	}
}

// baoInUse says why an OpenBao installation cannot be uninstalled: it
// wraps workspace keys, or has lent database accounts that still run.
func (m *Module) baoInUse(ctx context.Context, deployment string) error {
	b, err := m.baoByDeployment(ctx, deployment)
	if err != nil {
		return nil
	}
	var used bool
	if err = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM secret_backends b WHERE b.managed=$1 AND (b.transit_key<>''
 OR EXISTS(SELECT 1 FROM workspace_keys k WHERE k.key LIKE 'transit:'||b.id||':%') OR EXISTS(SELECT 1 FROM secret_leases l WHERE l.backend_id=b.id AND l.state IN ('active','pending'))))`, b.key()).Scan(&used); err != nil {
		return errors.New("Could not check what uses this OpenBao")
	}
	if used {
		return errors.New("This OpenBao wraps workspace keys or has lent database accounts. End both under Secret Backends first.")
	}
	return nil
}

// baoRemoved forgets the managed backend when the add-on is uninstalled.
// The installation keeps its keys, since the data volume stays: install
// it again with the same name to get it back.
func (m *Module) baoRemoved(ctx context.Context, deployment string) {
	b, err := m.baoByDeployment(ctx, deployment)
	if err != nil {
		return
	}
	_, _ = m.DB.Exec(ctx, `DELETE FROM secret_backends WHERE managed=$1`, b.key())
	_ = live.Publish(ctx, m.DB, "/secret-backends")
	_, _ = m.DB.Exec(ctx, `UPDATE openbao_installations SET deployment='' WHERE environment_id::text=$1 AND project=$2`, b.EnvironmentID, b.Project)
	if m.Alert != nil {
		_ = m.Alert(ctx, false, "openbao:"+b.key(), b.EnvironmentID, b.Project, "The OpenBao add-on was uninstalled")
	}
	_ = live.Publish(ctx, m.DB, "/addons/openbao")
}

func (m *Module) baoByDeployment(ctx context.Context, deployment string) (baoRow, error) {
	if deployment == "" {
		return baoRow{}, pgx.ErrNoRows
	}
	return scanBao(m.DB.QueryRow(ctx, `SELECT `+baoColumns+` FROM openbao_installations WHERE deployment=$1`, deployment))
}

// installation reads the installation a request names, for administrators.
func (m *Module) baoInstallation(w http.ResponseWriter, r *http.Request) (baoRow, bool) {
	if !platform.RequireRole(w, r, "admin") {
		return baoRow{}, false
	}
	b, err := m.baoByDeployment(r.Context(), r.PathValue("installation"))
	if err != nil {
		platform.Error(w, 404, "OpenBao installation not found")
		return baoRow{}, false
	}
	return b, true
}

type sealStatus struct {
	Initialized bool   `json:"initialized"`
	Sealed      bool   `json:"sealed"`
	T           int    `json:"t"`
	N           int    `json:"n"`
	Progress    int    `json:"progress"`
	Version     string `json:"version"`
}

// status reads an installation's seal status.
func (m *Module) baoStatus(ctx context.Context, b baoRow) BaoStatus {
	out := BaoStatus{Installation: b.Deployment, Address: b.Address, CoreHoldsKeys: b.sealedUnseal != "", InitializedAt: b.InitializedAt,
		InitializedBy: b.InitializedBy, UnsealedAt: b.UnsealedAt, Threshold: baoThreshold, Shares: baoShares,
		Snapshot: BaoSnapshot{EnvironmentID: b.EnvironmentID, Container: b.Project + "-openbao-1", Path: "/openbao/file/snapshots/wmi.snap",
			PreExec: []string{"sh", "-c", `mkdir -p /openbao/file/snapshots && BAO_TOKEN="$WMI_SNAPSHOT_TOKEN" bao operator raft snapshot save /openbao/file/snapshots/wmi.snap`}}}
	var backend BaoBackend
	var listed []string
	if m.DB.QueryRow(ctx, `SELECT id::text,name,is_default,workspaces::text[] FROM secret_backends WHERE managed=$1`, b.key()).Scan(&backend.ID, &backend.Name, &backend.Default, &listed) == nil {
		backend.Workspaces = len(listed)
		out.Backend = &backend
	}
	c, err := m.baoClient(b)
	if err != nil {
		out.State, out.Detail = "unreachable", err.Error()
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var s sealStatus
	if err := c.Do(ctx, "GET", "sys/seal-status", "", nil, &s); err != nil {
		out.State, out.Detail = "unreachable", err.Error()
		return out
	}
	out.Initialized, out.Sealed, out.Progress, out.Version = s.Initialized, s.Sealed, s.Progress, s.Version
	if s.T > 0 {
		out.Threshold, out.Shares = s.T, s.N
	}
	switch {
	case !s.Initialized:
		out.State, out.Detail = "uninitialized", "Initialise it to start using it"
	case s.Sealed:
		out.State, out.Detail = "sealed", "Deploys and runs that use bao:// references fail until it is unsealed"
	default:
		out.State = "unsealed"
	}
	return out
}

func (m *Module) baoStatusHandler(w http.ResponseWriter, r *http.Request) {
	b, ok := m.baoInstallation(w, r)
	if !ok {
		return
	}
	platform.JSON(w, 200, m.baoStatus(r.Context(), b))
}

// shares are the installation's unseal keys, opened.
func (m *Module) baoShares(b baoRow) ([]string, error) {
	if b.sealedUnseal == "" {
		return nil, errors.New("Core does not hold this installation's unseal keys")
	}
	raw, _, err := m.Vault.OpenFor("openbao-unseal", b.key(), b.sealedUnseal)
	if err != nil {
		return nil, errors.New("Could not decrypt the OpenBao unseal keys")
	}
	var keys []string
	if json.Unmarshal([]byte(raw), &keys) != nil {
		return nil, errors.New("The stored OpenBao unseal keys are damaged")
	}
	return keys, nil
}

// unseal submits Core's shares until the installation is unsealed.
func (m *Module) baoUnseal(ctx context.Context, b baoRow) error {
	keys, err := m.baoShares(b)
	if err != nil {
		return err
	}
	c, err := m.baoClient(b)
	if err != nil {
		return err
	}
	for _, k := range keys {
		var s sealStatus
		if err := c.Do(ctx, "POST", "sys/unseal", "", map[string]string{"key": k}, &s); err != nil {
			return err
		}
		if !s.Sealed {
			_, _ = m.DB.Exec(ctx, `UPDATE openbao_installations SET state='unsealed',unsealed_at=now() WHERE environment_id::text=$1 AND project=$2`, b.EnvironmentID, b.Project)
			_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: "WeManageIt", Action: "addon.openbao.unseal", Resource: "openbao/" + b.Deployment, Outcome: "success"})
			_ = live.Publish(ctx, m.DB, "/addons/openbao")
			return nil
		}
	}
	return errors.New("OpenBao is still sealed after Core gave its keys; they may belong to other data")
}

// BaoUnseal unseals the managed installation a secret backend belongs to
// (secretref.Unseal) and reports whether it is unsealed.
func (m *Module) BaoUnseal(ctx context.Context, key string) bool {
	environmentID, project, _ := strings.Cut(key, "/")
	b, err := scanBao(m.DB.QueryRow(ctx, `SELECT `+baoColumns+` FROM openbao_installations WHERE environment_id::text=$1 AND project=$2`, environmentID, project))
	return err == nil && m.baoUnseal(ctx, b) == nil
}

// baoUnsealHandler takes one share from an administrator, for when Core's
// keys cannot unseal it (such as after a restore onto another Core). The
// share goes straight to OpenBao and is never stored.
func (m *Module) baoUnsealHandler(w http.ResponseWriter, r *http.Request) {
	b, ok := m.baoInstallation(w, r)
	if !ok {
		return
	}
	var in BaoShare
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Share = strings.TrimSpace(in.Share)
	// No share: Unseal Now, with the keys Core holds.
	if in.Share == "" && b.sealedUnseal != "" {
		if err := m.baoUnseal(r.Context(), b); err != nil {
			platform.Error(w, 502, err.Error())
			return
		}
		platform.JSON(w, 200, m.baoStatus(r.Context(), b))
		return
	}
	if in.Share == "" || len(in.Share) > 256 {
		platform.Error(w, 400, "Enter one unseal key share")
		return
	}
	c, err := m.baoClient(b)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	var s sealStatus
	if err := c.Do(r.Context(), "POST", "sys/unseal", "", map[string]string{"key": in.Share}, &s); err != nil {
		platform.Audit(m.DB, r, "addon.openbao.unseal", "openbao/"+b.Deployment, "failed")
		platform.Error(w, 400, "OpenBao refused the share: "+err.Error())
		return
	}
	if !s.Sealed {
		_, _ = m.DB.Exec(r.Context(), `UPDATE openbao_installations SET state='unsealed',unsealed_at=now() WHERE environment_id::text=$1 AND project=$2`, b.EnvironmentID, b.Project)
	}
	platform.Audit(m.DB, r, "addon.openbao.unseal", "openbao/"+b.Deployment, "success")
	platform.JSON(w, 200, m.baoStatus(r.Context(), b))
}

// initLocks keeps two Initialise requests on this Core apart; the
// database lock keeps replicas apart.
var initLocks sync.Map

// baoInit initialises a new installation: see the package comment above.
func (m *Module) baoInit(w http.ResponseWriter, r *http.Request) {
	b, ok := m.baoInstallation(w, r)
	if !ok {
		return
	}
	if _, busy := initLocks.LoadOrStore(b.key(), true); busy {
		platform.Error(w, 409, "OpenBao is being initialised")
		return
	}
	defer initLocks.Delete(b.key())
	ctx := r.Context()
	// The lock belongs to one connection, which also has to release it.
	conn, err := m.DB.Acquire(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not start")
		return
	}
	defer conn.Release()
	var locked bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext('wmi.openbao.init:'||$1))`, b.key()).Scan(&locked); err != nil || !locked {
		platform.Error(w, 409, "OpenBao is being initialised")
		return
	}
	defer conn.Exec(context.Background(), `SELECT pg_advisory_unlock(hashtext('wmi.openbao.init:'||$1))`, b.key())
	out, err := m.initialise(ctx, b, platform.CurrentUser(r).Username)
	if err != nil {
		platform.Audit(m.DB, r, "addon.openbao.init", "openbao/"+b.Deployment, "failed")
		platform.Error(w, 400, err.Error())
		return
	}
	platform.Audit(m.DB, r, "addon.openbao.init", "openbao/"+b.Deployment, "success")
	platform.JSON(w, 200, out)
}

func (m *Module) initialise(ctx context.Context, b baoRow, actor string) (BaoInit, error) {
	c, err := m.baoClient(b)
	if err != nil {
		return BaoInit{}, err
	}
	var s sealStatus
	if err := c.Do(ctx, "GET", "sys/seal-status", "", nil, &s); err != nil {
		return BaoInit{}, fmt.Errorf("Could not reach OpenBao: %v", err)
	}
	if s.Initialized {
		return BaoInit{}, errors.New("OpenBao is already initialised")
	}
	var init struct {
		Keys      []string `json:"keys"`
		RootToken string   `json:"root_token"`
	}
	if err := c.Do(ctx, "POST", "sys/init", "", map[string]int{"secret_shares": baoShares, "secret_threshold": baoThreshold}, &init); err != nil {
		return BaoInit{}, fmt.Errorf("Initialise failed: %v", err)
	}
	if len(init.Keys) != baoShares || init.RootToken == "" {
		return BaoInit{}, errors.New("OpenBao answered Initialise without keys")
	}
	// Keep the keys before anything else can fail: without them the data
	// is lost.
	raw, _ := json.Marshal(init.Keys)
	if _, err := m.DB.Exec(ctx, `UPDATE openbao_installations SET unseal=$3,initialized_at=now(),initialized_by=$4 WHERE environment_id::text=$1 AND project=$2`,
		b.EnvironmentID, b.Project, m.Vault.SealFor("openbao-unseal", b.key(), string(raw)), actor); err != nil {
		return BaoInit{RecoveryKit: init.Keys, Threshold: baoThreshold, Status: m.baoStatus(ctx, b), Warning: "OpenBao is initialised but Core could not keep its unseal keys: this recovery kit is the only copy"}, nil
	}
	b, _ = scanBao(m.DB.QueryRow(ctx, `SELECT `+baoColumns+` FROM openbao_installations WHERE environment_id::text=$1 AND project=$2`, b.EnvironmentID, b.Project))
	kit := BaoInit{RecoveryKit: init.Keys, Threshold: baoThreshold}
	if err := m.baoUnseal(ctx, b); err != nil {
		kit.Status, kit.Warning = m.baoStatus(ctx, b), "OpenBao is initialised but did not unseal: "+err.Error()
		return kit, nil
	}
	if err := m.configure(ctx, c, b, init.RootToken); err != nil {
		kit.Status, kit.Warning = m.baoStatus(ctx, b), "OpenBao is initialised and unsealed, but setting it up failed: "+err.Error()
		return kit, nil
	}
	kit.Status = m.baoStatus(ctx, b)
	return kit, nil
}

// configure sets a new installation up with its root token, registers the
// managed backend and revokes the root token.
func (m *Module) configure(ctx context.Context, c *secretref.Client, b baoRow, root string) error {
	// A raft node takes a moment to become active after unsealing.
	deadline := time.Now().Add(30 * time.Second)
	for {
		err := c.Do(ctx, "GET", "sys/health", "", nil, nil)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("it did not become active: %v", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	steps := []struct {
		method, path string
		body         any
	}{
		{"POST", "sys/mounts/secret", map[string]any{"type": "kv", "options": map[string]string{"version": "2"}, "description": "WeManageIt"}},
		{"POST", "sys/auth/approle", map[string]string{"type": "approle"}},
		{"PUT", "sys/audit/stdout", map[string]any{"type": "file", "options": map[string]string{"file_path": "stdout"}}},
		{"PUT", "sys/policies/acl/wmi-core", map[string]string{"policy": baoPolicies["wmi-core"]}},
		{"PUT", "sys/policies/acl/wmi-snapshot", map[string]string{"policy": baoPolicies["wmi-snapshot"]}},
		{"POST", "auth/approle/role/wmi-core", map[string]any{"token_policies": []string{"wmi-core"}, "token_ttl": "1h", "token_max_ttl": "4h"}},
	}
	for _, s := range steps {
		if err := c.Do(ctx, s.method, s.path, root, s.body, nil); err != nil {
			return fmt.Errorf("%s: %v", s.path, err)
		}
	}
	var role struct {
		Data struct {
			RoleID   string `json:"role_id"`
			SecretID string `json:"secret_id"`
		} `json:"data"`
	}
	if err := c.Do(ctx, "GET", "auth/approle/role/wmi-core/role-id", root, nil, &role); err != nil {
		return fmt.Errorf("role ID: %v", err)
	}
	roleID := role.Data.RoleID
	if err := c.Do(ctx, "POST", "auth/approle/role/wmi-core/secret-id", root, map[string]string{"metadata": `{"owner":"wemanageit"}`}, &role); err != nil {
		return fmt.Errorf("secret ID: %v", err)
	}
	if roleID == "" || role.Data.SecretID == "" {
		return errors.New("OpenBao gave no AppRole credentials")
	}
	token, err := m.Vault.Open(b.sealedToken)
	if err != nil {
		return errors.New("could not decrypt the snapshot token")
	}
	if err := c.Do(ctx, "POST", "auth/token/create-orphan", root, map[string]any{"id": token, "policies": []string{"wmi-snapshot"}, "no_default_policy": true,
		"period": "768h", "display_name": "wmi-snapshot", "renewable": true}, nil); err != nil {
		return fmt.Errorf("snapshot token: %v", err)
	}
	if err := m.registerBackend(ctx, b, roleID, role.Data.SecretID); err != nil {
		return err
	}
	if err := c.Do(ctx, "POST", "auth/token/revoke-self", root, nil, nil); err != nil {
		return fmt.Errorf("revoking the root token: %v", err)
	}
	return nil
}

// registerBackend creates the managed secret backend (the connresources
// module's table): named openbao, or openbao-<n> when that is taken, and
// the default unless another backend is.
func (m *Module) registerBackend(ctx context.Context, b baoRow, roleID, secretID string) error {
	config, _ := json.Marshal(map[string]string{"address": b.Address, "mount": "secret", "roleId": roleID, "caCert": b.Cert})
	sealed := m.Vault.Seal(secretID)
	var taken []string
	_ = m.DB.QueryRow(ctx, `SELECT coalesce(array_agg(name),'{}') FROM secret_backends WHERE managed<>$1`, b.key()).Scan(&taken)
	name := "openbao"
	for n := 2; slices.Contains(taken, name); n++ {
		name = fmt.Sprintf("openbao-%d", n)
	}
	tag, err := m.DB.Exec(ctx, `UPDATE secret_backends SET config=config||$2::jsonb,secret=$3,version=version+1,updated_at=now() WHERE managed=$1`, b.key(), config, sealed)
	if err == nil && tag.RowsAffected() == 0 {
		_, err = m.DB.Exec(ctx, `INSERT INTO secret_backends(id,name,kind,config,secret,managed,is_default,updated_by)
 VALUES($1,$2,'openbao',$3,$4,$5,NOT EXISTS(SELECT 1 FROM secret_backends WHERE is_default),'WeManageIt')`, platform.ID(), name, config, sealed, b.key())
	}
	if err != nil {
		return errors.New("could not register the secret backend")
	}
	_ = live.Publish(ctx, m.DB, "/secret-backends")
	return nil
}

// baoWatch is the watcher's memory: since when each installation has not
// been unsealed, and what it was last seen as.
type baoWatch struct {
	mu    sync.Mutex
	since map[string]time.Time
	state map[string]string
}

// BaoAlertAfter is how long an installation may stay sealed or
// unreachable before an alert opens.
var BaoAlertAfter = 5 * time.Minute

// RunOpenBao checks every initialised installation every interval,
// unseals those it finds sealed, and alerts on those that stay sealed or
// unreachable.
func (m *Module) RunOpenBao(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		m.CheckOpenBao(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// CheckOpenBao is one pass of RunOpenBao.
func (m *Module) CheckOpenBao(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT `+baoColumns+` FROM openbao_installations WHERE unseal<>'' AND deployment<>''`)
	if err != nil {
		return
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (baoRow, error) { return scanBao(r) })
	if err != nil {
		return
	}
	m.bao.mu.Lock()
	if m.bao.since == nil {
		m.bao.since, m.bao.state = map[string]time.Time{}, map[string]string{}
	}
	m.bao.mu.Unlock()
	for _, b := range list {
		c, cancel := context.WithTimeout(ctx, 20*time.Second)
		s := m.baoStatus(c, b)
		if s.State == "sealed" && m.baoUnseal(c, b) == nil {
			s = m.baoStatus(c, b)
		}
		cancel()
		key := b.key()
		m.bao.mu.Lock()
		changed := m.bao.state[key] != s.State
		m.bao.state[key] = s.State
		since, bad := m.bao.since[key]
		if s.State == "unsealed" {
			delete(m.bao.since, key)
		} else if !bad {
			since = time.Now()
			m.bao.since[key] = since
		}
		m.bao.mu.Unlock()
		if changed {
			_, _ = m.DB.Exec(ctx, `UPDATE openbao_installations SET state=$3 WHERE environment_id::text=$1 AND project=$2`, b.EnvironmentID, b.Project, s.State)
			_ = live.Publish(ctx, m.DB, "/addons/openbao")
		}
		if m.Alert == nil {
			continue
		}
		if s.State == "unsealed" {
			if changed {
				_ = m.Alert(ctx, false, "openbao:"+key, b.EnvironmentID, b.Project, "OpenBao is unsealed")
			}
		} else if time.Since(since) >= BaoAlertAfter {
			_ = m.Alert(ctx, true, "openbao:"+key, b.EnvironmentID, b.Project, fmt.Sprintf("OpenBao %s has been %s since %s: %s", b.Project, s.State, since.Format(time.RFC3339), s.Detail))
		}
	}
}
