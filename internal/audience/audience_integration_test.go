//go:build integration

package audience_test

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaigncomposer/internal/audience"
	"smartcampaigncomposer/internal/contact"
	"smartcampaigncomposer/internal/content"
	"smartcampaigncomposer/internal/seed"
	"smartcampaigncomposer/internal/segment"
	"smartcampaigncomposer/internal/testutil/pgtest"
)

var now = time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)

var bothChannels = []content.Channel{content.SMS, content.Email}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec: %v\n%s", err, sql)
	}
}

func seedCities(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	exec(t, pool, `INSERT INTO cities (code, name) VALUES ('istanbul','İstanbul'), ('ankara','Ankara'), ('izmir','İzmir')`)
}

// testUser describes one user with the channel states under test.
type testUser struct {
	first, last string
	city        string
	lang        string
	phone       *string
	email       *string
	smsConsent  string // "granted", "revoked" or "" for no row
	mailConsent string
}

func str(s string) *string { return &s }

func (u testUser) insert(t *testing.T, pool *pgxpool.Pool) int64 {
	t.Helper()
	if u.lang == "" {
		u.lang = "tr"
	}
	var id int64
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO users (first_name, last_name, email, phone, city_code, language, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7) RETURNING id`,
		u.first, u.last, u.email, u.phone, u.city, u.lang, now.Add(-90*24*time.Hour)).Scan(&id); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	for ch, st := range map[string]string{"sms": u.smsConsent, "email": u.mailConsent} {
		if st != "" {
			exec(t, pool, `INSERT INTO user_consents (user_id, channel, status, updated_at) VALUES ($1, $2, $3, $4)`, id, ch, st, now)
		}
	}
	return id
}

func addEvent(t *testing.T, pool *pgxpool.Pool, userID int64, typ string, at time.Time) {
	t.Helper()
	exec(t, pool, `INSERT INTO events (user_id, type, occurred_at) VALUES ($1, $2, $3)`, userID, typ, at)
}

func ids(rs []audience.Recipient) []int64 {
	out := make([]int64, len(rs))
	for i, r := range rs {
		out[i] = r.UserID
	}
	return out
}

func inCity(codes ...string) segment.Node {
	return segment.Node{Field: segment.FieldCity, Op: segment.OpIn, Values: codes}
}

// TestPreview_BucketsOnHandmadeUsers pins every bucket and the precedence
// between them with hard-coded expectations.
func TestPreview_BucketsOnHandmadeUsers(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.NewMigratedPool(t)
	seedCities(t, pool)

	type wantBuckets struct{ sms, email audience.Bucket }
	cases := []struct {
		name string
		user testUser
		want wantBuckets
	}{
		{"both eligible", testUser{first: "Ayşe", last: "Yılmaz", city: "ankara", phone: str("+905321234567"), email: str("ayse@example.com"), smsConsent: "granted", mailConsent: "granted"},
			wantBuckets{audience.Eligible, audience.Eligible}},
		{"revoked and no row", testUser{first: "Mehmet", last: "Kaya", city: "ankara", phone: str("+905321234568"), email: str("m@example.com"), smsConsent: "revoked"},
			wantBuckets{audience.NoConsent, audience.NoConsent}},
		{"NULL and empty address", testUser{first: "Zeynep", last: "Demir", city: "ankara", email: str(""), smsConsent: "granted", mailConsent: "granted"},
			wantBuckets{audience.MissingAddress, audience.MissingAddress}},
		{"blank addresses incl. NBSP", testUser{first: "Elif", last: "Şahin", city: "ankara", phone: str("   "), email: str("\u00a0"), smsConsent: "granted", mailConsent: "granted"},
			wantBuckets{audience.MissingAddress, audience.MissingAddress}},
		{"invalid addresses", testUser{first: "Ali", last: "Çelik", city: "ankara", phone: str("05321234567"), email: str("not-an-email"), smsConsent: "granted", mailConsent: "granted"},
			wantBuckets{audience.InvalidAddress, audience.InvalidAddress}},
		{"padded addresses are trimmed", testUser{first: "Veli", last: "Öztürk", city: "ankara", phone: str("\t+905321234569\u00a0"), email: str(" \u3000v@example.com\n"), smsConsent: "granted", mailConsent: "granted"},
			wantBuckets{audience.Eligible, audience.Eligible}},
		{"no consent beats missing address", testUser{first: "Can", last: "Arslan", city: "ankara", smsConsent: "revoked", email: str("c@example.com"), mailConsent: "granted"},
			wantBuckets{audience.NoConsent, audience.Eligible}},
		{"outside the segment", testUser{first: "Deniz", last: "Koç", city: "izmir", phone: str("+905321234570"), email: str("d@example.com"), smsConsent: "granted", mailConsent: "granted"},
			wantBuckets{audience.Eligible, audience.Eligible}},
	}

	byID := map[int64]string{}
	for _, c := range cases {
		// The Go reference rule must agree with the table before SQL is tested.
		granted := func(s string) bool { return s == "granted" }
		addr := func(p *string) string {
			if p == nil {
				return ""
			}
			return *p
		}
		if got := audience.Classify(content.SMS, granted(c.user.smsConsent), addr(c.user.phone)); got != c.want.sms {
			t.Fatalf("%s: Classify(sms) = %s, table says %s", c.name, got, c.want.sms)
		}
		if got := audience.Classify(content.Email, granted(c.user.mailConsent), addr(c.user.email)); got != c.want.email {
			t.Fatalf("%s: Classify(email) = %s, table says %s", c.name, got, c.want.email)
		}
		byID[c.user.insert(t, pool)] = c.name
	}

	got, err := audience.Preview(ctx, pool, inCity("ankara"), bothChannels, now)
	if err != nil {
		t.Fatal(err)
	}
	want := audience.Breakdown{
		Matched: 7,
		Channels: map[content.Channel]audience.Counts{
			content.SMS:   {Eligible: 2, NoConsent: 2, MissingAddress: 2, InvalidAddress: 1},
			content.Email: {Eligible: 3, NoConsent: 1, MissingAddress: 2, InvalidAddress: 1},
		},
		ReachableAny: 3,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("breakdown\n got %+v\nwant %+v", got, want)
	}
	for ch, c := range got.Channels {
		if c.Total() != got.Matched {
			t.Errorf("%s buckets add up to %d, matched is %d", ch, c.Total(), got.Matched)
		}
	}

	sms, err := audience.Recipients(ctx, pool, inCity("ankara"), content.SMS, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(sms) != 2 || sms[0].FirstName != "Ayşe" || sms[0].CityName != "Ankara" || sms[0].Address != "+905321234567" ||
		sms[1].FirstName != "Veli" || sms[1].Address != "+905321234569" {
		t.Errorf("sms recipients = %+v (padding must be trimmed)", sms)
	}
	if len(sms) == 2 && sms[0].UserID >= sms[1].UserID {
		t.Error("recipients are not ordered by user id")
	}
	if len(sms) == got.Channels[content.SMS].Eligible && len(sms) != 2 {
		t.Error("unreachable")
	}

	email, err := audience.Recipients(ctx, pool, inCity("ankara"), content.Email, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(email) != got.Channels[content.Email].Eligible {
		t.Errorf("email recipients = %d, preview eligible = %d", len(email), got.Channels[content.Email].Eligible)
	}
	for _, r := range email {
		if r.Address != contact.Trim(r.Address) || r.Address == "" {
			t.Errorf("address %q is not trimmed", r.Address)
		}
	}
}

func TestPreview_SingleChannel(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.NewMigratedPool(t)
	seedCities(t, pool)
	testUser{first: "A", last: "B", city: "ankara", phone: str("+905321234567"), smsConsent: "granted"}.insert(t, pool)
	testUser{first: "C", last: "D", city: "ankara", phone: str("+905321234568"), smsConsent: "revoked"}.insert(t, pool)

	got, err := audience.Preview(ctx, pool, inCity("ankara"), []content.Channel{content.SMS}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Channels) != 1 || got.Matched != 2 || got.ReachableAny != 1 ||
		got.Channels[content.SMS] != (audience.Counts{Eligible: 1, NoConsent: 1}) {
		t.Errorf("got %+v", got)
	}
}

func TestPreview_EmptyAudience(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.NewMigratedPool(t)
	seedCities(t, pool)
	got, err := audience.Preview(ctx, pool, inCity("ankara"), bothChannels, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Matched != 0 || got.ReachableAny != 0 || got.Channels[content.SMS] != (audience.Counts{}) {
		t.Errorf("got %+v", got)
	}
	rs, err := audience.Recipients(ctx, pool, inCity("ankara"), content.SMS, now)
	if err != nil || len(rs) != 0 {
		t.Errorf("recipients = %v, err = %v", rs, err)
	}
}

// TestSegmentSemantics_EventWindows checks the window edges and the
// "added to cart but did not buy" logic against a real database.
func TestSegmentSemantics_EventWindows(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.NewMigratedPool(t)
	seedCities(t, pool)
	day := 24 * time.Hour
	mk := func(first, city string) int64 {
		return testUser{first: first, last: "T", city: city, phone: str("+905321234567"), smsConsent: "granted"}.insert(t, pool)
	}

	abandoner := mk("Abandoner", "istanbul")
	addEvent(t, pool, abandoner, "cart_add", now.Add(-5*day))

	buyer := mk("Buyer", "istanbul")
	addEvent(t, pool, buyer, "cart_add", now.Add(-5*day))
	addEvent(t, pool, buyer, "purchase", now.Add(-2*day))

	oldBuyer := mk("OldBuyer", "istanbul") // purchase outside the window does not count
	addEvent(t, pool, oldBuyer, "cart_add", now.Add(-5*day))
	addEvent(t, pool, oldBuyer, "purchase", now.Add(-31*day))

	staleCart := mk("StaleCart", "istanbul") // cart_add outside the window
	addEvent(t, pool, staleCart, "cart_add", now.Add(-31*day))

	edgeIn := mk("EdgeIn", "istanbul") // exactly 30 days ago: inside (>=)
	addEvent(t, pool, edgeIn, "cart_add", now.Add(-30*day))

	edgeOut := mk("EdgeOut", "istanbul")
	addEvent(t, pool, edgeOut, "cart_add", now.Add(-30*day-time.Second))

	future := mk("Future", "istanbul") // an event after "now" is not in the window
	addEvent(t, pool, future, "cart_add", now.Add(time.Hour))

	otherCity := mk("OtherCity", "ankara")
	addEvent(t, pool, otherCity, "cart_add", now.Add(-5*day))

	viewer := mk("Viewer", "istanbul")
	addEvent(t, pool, viewer, "page_view", now.Add(-5*day))

	brief := segment.Node{Op: segment.OpAnd, Children: []segment.Node{
		inCity("istanbul"),
		{Field: segment.FieldCartAdd, Op: segment.OpPerformed, WithinDays: ptr(30)},
		{Field: segment.FieldPurchase, Op: segment.OpNotPerformed, WithinDays: ptr(30)},
	}}
	rs, err := audience.Recipients(ctx, pool, brief, content.SMS, now)
	if err != nil {
		t.Fatal(err)
	}
	got := names(rs)
	want := []string{"Abandoner", "EdgeIn", "OldBuyer"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("brief segment matched %v, want %v", got, want)
	}

	// An OR group and a negation.
	either := segment.Node{Op: segment.OpOr, Children: []segment.Node{
		{Field: segment.FieldPurchase, Op: segment.OpPerformed, WithinDays: ptr(7)},
		{Field: segment.FieldPageView, Op: segment.OpPerformed, WithinDays: ptr(7)},
	}}
	rs, err = audience.Recipients(ctx, pool, either, content.SMS, now)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := names(rs), []string{"Buyer", "Viewer"}; !reflect.DeepEqual(got, want) {
		t.Errorf("or segment matched %v, want %v", got, want)
	}

	notAnkara := segment.Node{Field: segment.FieldCity, Op: segment.OpNotIn, Values: []string{"ankara"}}
	b, err := audience.Preview(ctx, pool, notAnkara, bothChannels, now)
	if err != nil {
		t.Fatal(err)
	}
	if b.Matched != 8 { // nine users, one in ankara
		t.Errorf("not_in matched %d, want 8", b.Matched)
	}
}

func ptr(i int) *int { return &i }

func names(rs []audience.Recipient) []string {
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = r.FirstName
	}
	sort.Strings(out)
	return out
}

// TestSegmentInjectionAgainstRealDatabase sends hostile values through the
// whole path. Nothing may run as SQL, and the data must survive.
func TestSegmentInjectionAgainstRealDatabase(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.NewMigratedPool(t)
	seedCities(t, pool)
	testUser{first: "A", last: "B", city: "ankara", phone: str("+905321234567"), smsConsent: "granted"}.insert(t, pool)

	for _, h := range []string{
		"'; DROP TABLE users; --",
		"ankara' OR '1'='1",
		"ankara') OR (1=1) --",
		`\'; DELETE FROM user_consents; --`,
	} {
		for _, op := range []string{segment.OpEq, segment.OpIn, segment.OpNotIn} {
			n := segment.Node{Field: segment.FieldCity, Op: op, Values: []string{h}}
			b, err := audience.Preview(ctx, pool, n, bothChannels, now)
			if err != nil {
				t.Fatalf("%s %q: %v", op, h, err)
			}
			wantMatched := 0
			if op == segment.OpNotIn { // the one user's city is not the hostile string
				wantMatched = 1
			}
			if b.Matched != wantMatched {
				t.Errorf("%s %q matched %d, want %d (injection widened the segment?)", op, h, b.Matched, wantMatched)
			}
		}
	}
	var users, consents int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM users), (SELECT count(*) FROM user_consents)`).Scan(&users, &consents); err != nil {
		t.Fatal(err)
	}
	if users != 1 || consents != 1 {
		t.Errorf("data changed: users=%d consents=%d", users, consents)
	}
}

// TestAddressWhitespaceParity closes the Phase 1 risk: Go trims with
// strings.TrimSpace, SQL with btrim(x, TrimCutset). For every kind of
// whitespace the two must classify a padded address identically, and
// characters that are not whitespace (zero-width space, BOM) must not be
// trimmed by either.
func TestAddressWhitespaceParity(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.NewMigratedPool(t)
	seedCities(t, pool)

	const phone = "+905321234567"
	var pads []rune
	for _, r := range contact.TrimCutset {
		pads = append(pads, r)
	}
	pads = append(pads, '\u200b', '\ufeff', '\u2060') // look like spaces, are not whitespace

	type probe struct {
		name  string
		phone string
		want  audience.Bucket
	}
	var probes []probe
	for _, p := range pads {
		probes = append(probes, probe{fmt.Sprintf("U+%04X around phone", p), string(p) + phone + string(p), audience.Classify(content.SMS, true, string(p)+phone+string(p))})
		probes = append(probes, probe{fmt.Sprintf("U+%04X alone", p), string(p), audience.Classify(content.SMS, true, string(p))})
	}

	idToProbe := map[int64]probe{}
	for _, p := range probes {
		id := testUser{first: "P", last: "Q", city: "ankara", phone: str(p.phone), smsConsent: "granted"}.insert(t, pool)
		idToProbe[id] = p
	}

	// The ids Postgres considers eligible must be exactly the ids Go does.
	rs, err := audience.Recipients(ctx, pool, inCity("ankara"), content.SMS, now)
	if err != nil {
		t.Fatal(err)
	}
	gotEligible := map[int64]bool{}
	for _, r := range rs {
		gotEligible[r.UserID] = true
		if r.Address != phone {
			t.Errorf("%s: address %q was not trimmed to %q", idToProbe[r.UserID].name, r.Address, phone)
		}
	}
	eligibleProbes := 0
	for id, p := range idToProbe {
		wantEligible := p.want == audience.Eligible
		if wantEligible {
			eligibleProbes++
		}
		if gotEligible[id] != wantEligible {
			t.Errorf("%s: SQL eligible=%v, Go eligible=%v", p.name, gotEligible[id], wantEligible)
		}
	}
	if eligibleProbes < 20 || eligibleProbes == len(probes) {
		t.Errorf("probe set is not meaningful: %d of %d eligible", eligibleProbes, len(probes))
	}

	// The bucket counts agree too (missing vs invalid for the "alone" probes).
	b, err := audience.Preview(ctx, pool, inCity("ankara"), []content.Channel{content.SMS}, now)
	if err != nil {
		t.Fatal(err)
	}
	var want audience.Counts
	for _, p := range probes {
		switch p.want {
		case audience.Eligible:
			want.Eligible++
		case audience.MissingAddress:
			want.MissingAddress++
		case audience.InvalidAddress:
			want.InvalidAddress++
		}
	}
	if b.Channels[content.SMS] != want {
		t.Errorf("counts\n got %+v\nwant %+v", b.Channels[content.SMS], want)
	}
}

// TestEmailInnerWhitespaceParity probes the one place where Go (RE2,
// ASCII-only [:space:]) and Postgres (locale-aware [:space:]) could differ:
// non-ASCII whitespace inside an address.
func TestEmailInnerWhitespaceParity(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.NewMigratedPool(t)
	seedCities(t, pool)
	addrs := []string{
		"a b@example.com",      // ASCII space inside
		"a\tb@example.com",     // tab inside
		"a\u00a0b@example.com", // NBSP inside
		"a\u3000b@example.com", // ideographic space inside
		"a@exa\u2003mple.com",  // em space in the domain
		"ayse@example.com",     // control: valid
	}
	idToAddr := map[int64]string{}
	for _, a := range addrs {
		id := testUser{first: "E", last: "F", city: "ankara", email: str(a), mailConsent: "granted"}.insert(t, pool)
		idToAddr[id] = a
	}
	rs, err := audience.Recipients(ctx, pool, inCity("ankara"), content.Email, now)
	if err != nil {
		t.Fatal(err)
	}
	got := map[int64]bool{}
	for _, r := range rs {
		got[r.UserID] = true
	}
	for id, a := range idToAddr {
		goEligible := audience.Classify(content.Email, true, a) == audience.Eligible
		if got[id] != goEligible {
			t.Errorf("%q: SQL eligible=%v, Go eligible=%v", a, got[id], goEligible)
		}
	}
}

// ── cross-check on the real seed data ────────────────────────────────────────

// reference evaluates a segment in plain Go over the generated data set. It
// shares no code with the SQL compiler.
type reference struct {
	users    map[int64]seed.User
	consent  map[int64]map[string]string
	events   map[int64][]seed.Event
	cityName map[string]string
}

func newReference(ds seed.Dataset) reference {
	r := reference{users: map[int64]seed.User{}, consent: map[int64]map[string]string{}, events: map[int64][]seed.Event{}, cityName: map[string]string{}}
	for _, u := range ds.Users {
		r.users[u.ID] = u
	}
	for _, c := range ds.Consents {
		if r.consent[c.UserID] == nil {
			r.consent[c.UserID] = map[string]string{}
		}
		r.consent[c.UserID][c.Channel] = c.Status
	}
	for _, e := range ds.Events {
		r.events[e.UserID] = append(r.events[e.UserID], e)
	}
	for _, c := range ds.Cities {
		r.cityName[c.Code] = c.Name
	}
	return r
}

func (r reference) match(u seed.User, n segment.Node, at time.Time) bool {
	switch n.Op {
	case segment.OpAnd:
		for _, c := range n.Children {
			if !r.match(u, c, at) {
				return false
			}
		}
		return true
	case segment.OpOr:
		for _, c := range n.Children {
			if r.match(u, c, at) {
				return true
			}
		}
		return false
	}
	in := func(v string) bool {
		for _, x := range n.Values {
			if x == v {
				return true
			}
		}
		return false
	}
	switch n.Field {
	case segment.FieldCity, segment.FieldLanguage:
		v := u.CityCode
		if n.Field == segment.FieldLanguage {
			v = u.Language
		}
		if n.Op == segment.OpNotIn {
			return !in(v)
		}
		return in(v)
	}
	from := at.Add(-time.Duration(*n.WithinDays) * 24 * time.Hour)
	found := false
	for _, e := range r.events[u.ID] {
		if e.Type == n.Field && !e.OccurredAt.Before(from) && !e.OccurredAt.After(at) {
			found = true
			break
		}
	}
	return found == (n.Op == segment.OpPerformed)
}

func (r reference) bucket(u seed.User, ch content.Channel) audience.Bucket {
	addr := u.Email
	if ch == content.SMS {
		addr = u.Phone
	}
	a := ""
	if addr != nil {
		a = *addr
	}
	return audience.Classify(ch, r.consent[u.ID][string(ch)] == "granted", a)
}

// expected computes the breakdown and the eligible ids per channel.
func (r reference) expected(n segment.Node, at time.Time) (audience.Breakdown, map[content.Channel][]int64) {
	b := audience.Breakdown{Channels: map[content.Channel]audience.Counts{}}
	elig := map[content.Channel][]int64{}
	var all []int64
	for id := range r.users {
		all = append(all, id)
	}
	sort.Slice(all, func(i, j int) bool { return all[i] < all[j] })
	for _, id := range all {
		u := r.users[id]
		if !r.match(u, n, at) {
			continue
		}
		b.Matched++
		reachable := false
		for _, ch := range bothChannels {
			c := b.Channels[ch]
			switch r.bucket(u, ch) {
			case audience.Eligible:
				c.Eligible++
				elig[ch] = append(elig[ch], id)
				reachable = true
			case audience.NoConsent:
				c.NoConsent++
			case audience.MissingAddress:
				c.MissingAddress++
			case audience.InvalidAddress:
				c.InvalidAddress++
			}
			b.Channels[ch] = c
		}
		if reachable {
			b.ReachableAny++
		}
	}
	return b, elig
}

func TestPreview_MatchesIndependentGoReferenceOnSeedData(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.NewMigratedPool(t)
	ds := seed.Generate(seed.Config{Seed: seed.DefaultSeed, Users: seed.DefaultUsers, Anchor: now})
	if err := seed.Load(ctx, pool, ds, seed.LoadOptions{}); err != nil {
		t.Fatal(err)
	}
	ref := newReference(ds)

	segments := map[string]segment.Node{
		"example brief": {Op: segment.OpAnd, Children: []segment.Node{
			inCity("istanbul"),
			{Field: segment.FieldCartAdd, Op: segment.OpPerformed, WithinDays: ptr(30)},
			{Field: segment.FieldPurchase, Op: segment.OpNotPerformed, WithinDays: ptr(30)},
		}},
		"everyone": {Field: segment.FieldLanguage, Op: segment.OpNotIn, Values: []string{"zz"}},
		"two cities or recent buyers, not english": {Op: segment.OpAnd, Children: []segment.Node{
			{Op: segment.OpOr, Children: []segment.Node{
				inCity("istanbul", "ankara"),
				{Field: segment.FieldPurchase, Op: segment.OpPerformed, WithinDays: ptr(60)},
			}},
			{Field: segment.FieldLanguage, Op: segment.OpNotIn, Values: []string{"en"}},
		}},
		"page viewers who never added to cart this year": {Op: segment.OpAnd, Children: []segment.Node{
			{Field: segment.FieldPageView, Op: segment.OpPerformed, WithinDays: ptr(14)},
			{Field: segment.FieldCartAdd, Op: segment.OpNotPerformed, WithinDays: ptr(365)},
		}},
	}
	for name, seg := range segments {
		t.Run(name, func(t *testing.T) {
			if issues := segment.Validate(seg, citySet(ds)); len(issues) != 0 {
				t.Fatalf("test segment is invalid: %v", issues)
			}
			want, wantElig := ref.expected(seg, now)
			got, err := audience.Preview(ctx, pool, seg, bothChannels, now)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("breakdown\n got %+v\nwant %+v", got, want)
			}
			for ch, c := range got.Channels {
				if c.Total() != got.Matched {
					t.Errorf("%s: buckets add up to %d, matched is %d", ch, c.Total(), got.Matched)
				}
			}
			for _, ch := range bothChannels {
				rs, err := audience.Recipients(ctx, pool, seg, ch, now)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(ids(rs), nonNil(wantElig[ch])) {
					t.Errorf("%s recipients differ from the reference (%d vs %d)", ch, len(rs), len(wantElig[ch]))
				}
				if len(rs) != got.Channels[ch].Eligible {
					t.Errorf("%s: %d recipients but preview says %d eligible: approval would not match the preview", ch, len(rs), got.Channels[ch].Eligible)
				}
			}
		})
	}

	// The "everyone" segment must exercise every bucket, or the comparison
	// above would be vacuous.
	all, err := audience.Preview(ctx, pool, segments["everyone"], bothChannels, now)
	if err != nil {
		t.Fatal(err)
	}
	if all.Matched != seed.DefaultUsers {
		t.Fatalf("everyone matched %d, want %d", all.Matched, seed.DefaultUsers)
	}
	for ch, c := range all.Channels {
		if c.Eligible == 0 || c.NoConsent == 0 || c.MissingAddress == 0 || c.InvalidAddress == 0 {
			t.Errorf("%s: a bucket is empty on the seed data: %+v", ch, c)
		}
	}
	if b, _ := audience.Preview(ctx, pool, segments["example brief"], bothChannels, now); b.Matched == 0 {
		t.Error("the example brief segment matches nobody in the seed data")
	}
}

func citySet(ds seed.Dataset) map[string]struct{} {
	m := map[string]struct{}{}
	for _, c := range ds.Cities {
		m[c.Code] = struct{}{}
	}
	return m
}

func nonNil(s []int64) []int64 {
	if s == nil {
		return []int64{}
	}
	return s
}
