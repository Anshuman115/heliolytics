package store

import "testing"

func TestBriefsWantedNeedsBothSwitches(t *testing.T) {
	st := newTestStore(t)
	check := func(name string, want bool) {
		t.Helper()
		if got, err := st.BriefsWanted(t.Context()); err != nil || got != want {
			t.Fatalf("%s: wanted = %v, %v, want %v", name, got, err, want)
		}
	}
	check("not set up", false)
	if _, err := st.pool.Exec(t.Context(), `INSERT INTO ai_settings (service, base_url, model, format, tested_at)
		VALUES ('chatgpt', '', 'fake', 'responses', now())`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name            string
		enabled, briefs bool
	}{
		{"both on", true, true}, {"briefs off", true, false}, {"AI off", false, true}, {"both off", false, false},
	} {
		if _, err := st.pool.Exec(t.Context(), `UPDATE ai_settings SET enabled = $1, briefs = $2`, tc.enabled, tc.briefs); err != nil {
			t.Fatal(err)
		}
		check(tc.name, tc.enabled && tc.briefs)
	}
}
