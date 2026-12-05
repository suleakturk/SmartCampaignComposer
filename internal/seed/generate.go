// Package seed generates and loads the fake customer data set.
//
// Generation is deterministic: the same Config always yields the same users,
// consents and events. Timestamps are offsets from Config.Anchor, so a data
// set generated "today" always contains recent behaviour (for example cart
// additions in the last 30 days) while staying reproducible for a fixed anchor.
//
// The data deliberately contains the edge cases the pipeline must handle:
// missing and malformed phone numbers and e-mail addresses, missing and
// revoked consents, Turkish characters that force UCS-2 SMS encoding and long
// names that stress the one-segment SMS limit.
package seed

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"time"
)

// Config controls generation.
type Config struct {
	Seed   uint64
	Users  int
	Anchor time.Time // "now" of the data set; event times lie before it
}

// DefaultSeed is used by cmd/seed unless overridden.
const DefaultSeed uint64 = 20261205

// DefaultUsers is the default population size.
const DefaultUsers = 5000

// City is a row of the cities table.
type City struct {
	Code string
	Name string
}

// User is a row of the users table. A nil Email or Phone is stored as NULL.
type User struct {
	ID        int64
	FirstName string
	LastName  string
	Email     *string
	Phone     *string
	CityCode  string
	Language  string
	CreatedAt time.Time
}

// Consent is a row of user_consents.
type Consent struct {
	UserID    int64
	Channel   string
	Status    string
	UpdatedAt time.Time
}

// Event is a row of events. A nil Amount is stored as NULL.
type Event struct {
	UserID     int64
	Type       string
	Amount     *float64
	OccurredAt time.Time
}

// Dataset is a complete generated data set.
type Dataset struct {
	Cities   []City
	Users    []User
	Consents []Consent
	Events   []Event
}

// Cities used by the seed. Istanbul is weighted heavily, as in reality.
var Cities = []City{
	{"istanbul", "İstanbul"},
	{"ankara", "Ankara"},
	{"izmir", "İzmir"},
	{"bursa", "Bursa"},
	{"antalya", "Antalya"},
	{"adana", "Adana"},
	{"konya", "Konya"},
	{"gaziantep", "Gaziantep"},
	{"kocaeli", "Kocaeli"},
	{"eskisehir", "Eskişehir"},
	{"trabzon", "Trabzon"},
	{"diyarbakir", "Diyarbakır"},
	{"mugla", "Muğla"},
}

// cityWeights align with Cities; they sum to 100.
var cityWeights = []int{30, 12, 10, 7, 7, 5, 5, 4, 4, 4, 4, 4, 4}

var firstNames = []string{
	"Ayşe", "Mehmet", "Zeynep", "Mustafa", "Elif", "Ahmet", "Şule", "Çağrı", "Gökhan", "İsmail",
	"Özge", "Ümit", "Can", "Deniz", "Ece", "Burak", "Emre", "Merve", "Fatma", "Hüseyin",
	"Ömer", "Ali", "Selin", "Kerem", "Ebru", "Tolga", "Yusuf", "Irmak", "Ilgın", "Barış",
	"Doğan", "Sena", "Cem", "Derya", "Kıvılcım", "Abdurrahman", "Muhammed Emin", "Ada", "Efe", "Nur",
}

var lastNames = []string{
	"Yılmaz", "Kaya", "Demir", "Şahin", "Çelik", "Yıldız", "Yıldırım", "Öztürk", "Aydın", "Özdemir",
	"Arslan", "Doğan", "Kılıç", "Aslan", "Çetin", "Kara", "Koç", "Kurt", "Özkan", "Şimşek",
	"Polat", "Erdem", "Güneş", "Acar", "Karagöz", "Bozkurt",
}

var emailDomains = []string{"example.com", "example.org", "example.net"}

// Probabilities (per mille) of address and consent states.
const (
	emailMissingPM = 40 // 4% no e-mail
	emailInvalidPM = 20 // 2% malformed e-mail
	phoneMissingPM = 60 // 6% no phone
	phoneInvalidPM = 20 // 2% malformed phone

	smsGrantedPM   = 700
	smsRevokedPM   = 100 // remaining 20%: no consent row
	emailGrantedPM = 750
	emailRevokedPM = 80 // remaining 17%: no consent row

	englishPM = 80 // 8% language 'en'
)

// Generate builds a deterministic data set.
func Generate(cfg Config) Dataset {
	if cfg.Users < 0 {
		cfg.Users = 0
	}
	g := generator{
		// A seeded PRNG is the point: fake data must be reproducible. Nothing
		// security-sensitive is derived from it.
		rng:    rand.New(rand.NewPCG(cfg.Seed, cfg.Seed^0x9e3779b97f4a7c15)), //nolint:gosec // deterministic test data
		anchor: cfg.Anchor.UTC(),
	}
	ds := Dataset{Cities: append([]City(nil), Cities...)}
	ds.Users = make([]User, 0, cfg.Users)
	for i := 1; i <= cfg.Users; i++ {
		u := g.user(int64(i))
		ds.Users = append(ds.Users, u)
		ds.Consents = append(ds.Consents, g.consents(u)...)
		ds.Events = append(ds.Events, g.events(u)...)
	}
	return ds
}

type generator struct {
	rng    *rand.Rand
	anchor time.Time
}

func (g *generator) pm(perMille int) bool { return g.rng.IntN(1000) < perMille }

func (g *generator) pick(list []string) string { return list[g.rng.IntN(len(list))] }

// ago returns anchor minus a random duration in [minDays, maxDays) days,
// truncated to the second so values round-trip through Postgres unchanged.
func (g *generator) ago(minDays, maxDays int) time.Time {
	span := time.Duration(maxDays-minDays) * 24 * time.Hour
	d := time.Duration(minDays)*24*time.Hour + time.Duration(g.rng.Int64N(int64(span)))
	return g.anchor.Add(-d).Truncate(time.Second)
}

func (g *generator) user(id int64) User {
	first := g.pick(firstNames)
	last := g.pick(lastNames)
	u := User{
		ID:        id,
		FirstName: first,
		LastName:  last,
		CityCode:  g.city(),
		Language:  "tr",
		CreatedAt: g.ago(30, 720),
	}
	if g.pm(englishPM) {
		u.Language = "en"
	}
	u.Email = g.email(first, last, id)
	u.Phone = g.phone()
	return u
}

func (g *generator) city() string {
	n := g.rng.IntN(100)
	for i, w := range cityWeights {
		if n < w {
			return Cities[i].Code
		}
		n -= w
	}
	return Cities[0].Code
}

func (g *generator) email(first, last string, id int64) *string {
	r := g.rng.IntN(1000)
	local := fmt.Sprintf("%s.%s%d", ascii(first), ascii(last), id)
	switch {
	case r < emailMissingPM:
		if r%2 == 0 {
			return nil // NULL
		}
		return ptr("") // empty string: also "missing"
	case r < emailMissingPM+emailInvalidPM:
		bad := []string{
			local + "@",                   // no domain
			local + "." + emailDomains[0], // no @
			strings.Replace(local, ".", " ", 1) + "@" + emailDomains[0], // space
			local + "@example", // no dot in domain
		}
		return ptr(bad[r%len(bad)])
	default:
		return ptr(local + "@" + g.pick(emailDomains))
	}
}

func (g *generator) phone() *string {
	r := g.rng.IntN(1000)
	digits := fmt.Sprintf("5%02d%07d", 30+g.rng.IntN(30), g.rng.IntN(10_000_000))
	switch {
	case r < phoneMissingPM:
		if r%2 == 0 {
			return nil
		}
		return ptr("")
	case r < phoneMissingPM+phoneInvalidPM:
		bad := []string{
			"0" + digits,                           // national format
			"+90" + digits[:5],                     // too short
			"+90 " + digits[:3] + " " + digits[3:], // spaces
		}
		return ptr(bad[r%len(bad)])
	default:
		return ptr("+90" + digits)
	}
}

func (g *generator) consents(u User) []Consent {
	var out []Consent
	add := func(channel string, grantedPM, revokedPM int) {
		r := g.rng.IntN(1000)
		var status string
		switch {
		case r < grantedPM:
			status = "granted"
		case r < grantedPM+revokedPM:
			status = "revoked"
		default:
			return // no row: no consent
		}
		out = append(out, Consent{UserID: u.ID, Channel: channel, Status: status, UpdatedAt: g.ago(1, 30)})
	}
	add("sms", smsGrantedPM, smsRevokedPM)
	add("email", emailGrantedPM, emailRevokedPM)
	return out
}

// events produces page views, cart additions and purchases. About 45% of
// users added to cart in the last 60 days; half of those bought afterwards,
// the rest are cart abandoners (the case study's example audience).
func (g *generator) events(u User) []Event {
	var out []Event
	for range g.rng.IntN(9) {
		out = append(out, Event{UserID: u.ID, Type: "page_view", OccurredAt: g.ago(0, 90)})
	}
	if g.pm(450) {
		var last time.Time
		for range 1 + g.rng.IntN(3) {
			t := g.ago(0, 60)
			if t.After(last) {
				last = t
			}
			out = append(out, Event{UserID: u.ID, Type: "cart_add", Amount: g.amount(), OccurredAt: t})
		}
		if g.pm(500) {
			// Purchase after the latest cart addition, never after the anchor.
			gap := time.Duration(1+g.rng.IntN(72)) * time.Hour
			t := last.Add(gap)
			if t.After(g.anchor) {
				t = g.anchor.Add(-time.Minute).Truncate(time.Second)
			}
			out = append(out, Event{UserID: u.ID, Type: "purchase", Amount: g.amount(), OccurredAt: t})
		}
	}
	if g.pm(200) {
		out = append(out, Event{UserID: u.ID, Type: "purchase", Amount: g.amount(), OccurredAt: g.ago(60, 180)})
	}
	return out
}

func (g *generator) amount() *float64 {
	cents := 1_000 + g.rng.IntN(500_000) // 10.00 – 5,009.99
	v := float64(cents) / 100
	return &v
}

var asciiReplacer = strings.NewReplacer(
	"ç", "c", "Ç", "c", "ğ", "g", "Ğ", "g", "ı", "i", "I", "i", "İ", "i",
	"ö", "o", "Ö", "o", "ş", "s", "Ş", "s", "ü", "u", "Ü", "u", " ", "",
)

// ascii turns a Turkish name into a lower-case ASCII e-mail local part.
func ascii(s string) string {
	return strings.ToLower(asciiReplacer.Replace(s))
}

func ptr(s string) *string { return &s }
