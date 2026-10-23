package stacks

import (
	"context"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// DeclaredService is a service declared in a saved Compose definition.
type DeclaredService struct {
	Name  string `json:"name"`
	Image string `json:"image"`
	// Build is set when the service builds its image instead.
	Build bool `json:"build,omitempty"`
}

// StackServices lists one saved stack's declared services.
type StackServices struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	EnvironmentID string            `json:"environmentId"`
	Services      []DeclaredService `json:"services"`
}

// DeclaredServices parses the services of a Compose definition. Definitions
// that do not parse have none; deploys report those errors.
func DeclaredServices(definition string) []DeclaredService {
	var doc struct {
		Services map[string]struct {
			Image string `yaml:"image"`
			Build any    `yaml:"build"`
		} `yaml:"services"`
	}
	out := []DeclaredService{}
	if yaml.Unmarshal([]byte(definition), &doc) != nil {
		return out
	}
	for name, s := range doc.Services {
		out = append(out, DeclaredService{Name: name, Image: s.Image, Build: s.Build != nil})
	}
	slices.SortFunc(out, func(a, b DeclaredService) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// Definitions calls each with every saved stack's opened definition, so a
// reader such as the inventory can extract structure (services,
// depends_on) without the plaintext leaving the call. Stacks whose
// definition cannot be opened are skipped.
func (m *Module) Definitions(ctx context.Context, each func(id, name, environmentID, definition string)) error {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,environment_id::text,definition FROM stacks ORDER BY name`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, env, sealed string
		if err := rows.Scan(&id, &name, &env, &sealed); err != nil {
			return err
		}
		definition, err := m.Vault.Open(sealed)
		if err != nil {
			continue
		}
		each(id, name, env, definition)
	}
	return rows.Err()
}

// Services returns the declared services of every saved stack.
func (m *Module) Services(ctx context.Context) ([]StackServices, error) {
	rows, err := m.DB.Query(ctx, `SELECT id,name,environment_id,definition FROM stacks ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StackServices{}
	for rows.Next() {
		var s StackServices
		var sealed string
		if err := rows.Scan(&s.ID, &s.Name, &s.EnvironmentID, &sealed); err != nil {
			return nil, err
		}
		definition, err := m.Vault.Open(sealed)
		if err != nil {
			continue
		}
		s.Services = DeclaredServices(definition)
		out = append(out, s)
	}
	return out, rows.Err()
}
