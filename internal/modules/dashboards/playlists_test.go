package dashboards

import "testing"

func TestCheckPlaylist(t *testing.T) {
	ok := PlaylistInput{Name: " Wall ", Items: []PlaylistItem{{Type: "dashboard_by_tag", Value: " ops "}}}
	if err := checkPlaylist(&ok); err != nil {
		t.Fatal(err)
	}
	if ok.Name != "Wall" || ok.Interval != "5m" || ok.Items[0].Value != "ops" {
		t.Fatalf("not normalised: %+v", ok)
	}
	for name, in := range map[string]PlaylistInput{
		"no name":      {Items: []PlaylistItem{{Type: "dashboard_by_tag", Value: "x"}}},
		"no items":     {Name: "a"},
		"short":        {Name: "a", Interval: "5s", Items: []PlaylistItem{{Type: "dashboard_by_tag", Value: "x"}}},
		"bad interval": {Name: "a", Interval: "5 minutes", Items: []PlaylistItem{{Type: "dashboard_by_tag", Value: "x"}}},
		"bad type":     {Name: "a", Items: []PlaylistItem{{Type: "dashboard_by_id", Value: "1"}}},
		"bad uid":      {Name: "a", Items: []PlaylistItem{{Type: "dashboard_by_uid", Value: "a b/c"}}},
	} {
		if err := checkPlaylist(&in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
