package clickguard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// window is Window: an arrival window.
type window struct {
	Start string `json:"start"`
	End   string `json:"end"`
	Label string `json:"label"`
}

// service is ServiceInfo.
type service struct {
	Name           *string `json:"name"`
	DurationMin    int     `json:"duration_min"`
	PriceFromCents *int    `json:"price_from_cents,omitempty"`
}

// person is BookedWorker.
type person struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// crew is BookingCrew: the scheduled visit.
type crew struct {
	Date    string   `json:"date"`
	Arrival string   `json:"arrival"`
	Crew    []string `json:"crew"`
}

// bookingJSON is Booking.
type bookingJSON struct {
	ID        *string `json:"id"`
	Status    string  `json:"status"`
	Date      string  `json:"date"`
	Window    window  `json:"window"`
	Worker    *person `json:"worker"`
	Backup    *person `json:"backup"`
	Service   service `json:"service"`
	Zip       string  `json:"zip"`
	Confirmed *crew   `json:"confirmed"`
}

type booking struct{ bookingJSON }

// bookingSetup is the company's booking settings and people, from the document's
// examples (BookingOptions, and the people its examples name).
type bookingSetup struct {
	Windows            []window  `json:"windows"`
	Timezone           string    `json:"timezone"`
	Services           []service `json:"services"`
	DefaultDurationMin int       `json:"default_duration_min"`
	loc                *time.Location
	people             map[string]string // id → name
}

func loadBookingSetup(spec []byte) (bookingSetup, error) {
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Examples []json.RawMessage `json:"examples"`
			} `json:"schemas"`
		} `json:"components"`
	}
	var s bookingSetup
	if err := json.Unmarshal(spec, &doc); err != nil {
		return s, err
	}
	ex := doc.Components.Schemas["BookingOptions"].Examples
	if len(ex) == 0 {
		return s, errors.New("clickguard: the document has no BookingOptions example")
	}
	if err := json.Unmarshal(ex[0], &s); err != nil {
		return s, err
	}
	loc, err := time.LoadLocation(s.Timezone)
	if err != nil {
		return s, err
	}
	s.loc = loc
	s.people = map[string]string{}
	var all any
	_ = json.Unmarshal(spec, &all)
	collectPeople(all, s.people)
	return s, nil
}

// collectPeople finds the people the examples name: objects with an id w… and a name.
func collectPeople(v any, people map[string]string) {
	switch x := v.(type) {
	case map[string]any:
		id, _ := x["id"].(string)
		name, _ := x["name"].(string)
		if strings.HasPrefix(id, "w") && strings.Contains(id, "-") && name != "" {
			people[id] = name
		}
		for _, e := range x {
			collectPeople(e, people)
		}
	case []any:
		for _, e := range x {
			collectPeople(e, people)
		}
	}
}

const dateLayout = "2006-01-02"

// bookableDays are the first and the last bookable day: tomorrow and 30 days on, in the
// company's timezone.
func (m *Mock) bookableDays() (time.Time, time.Time) {
	now := m.opts.Now().In(m.setup.loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	return today.AddDate(0, 0, 1), today.AddDate(0, 0, 30)
}

// bookingOptions is GET /booking/options.
func (m *Mock) bookingOptions() any {
	from, until := m.bookableDays()
	return struct {
		OK                 bool      `json:"ok"`
		Windows            []window  `json:"windows"`
		Timezone           string    `json:"timezone"`
		BookableFrom       string    `json:"bookable_from"`
		BookableUntil      string    `json:"bookable_until"`
		Services           []service `json:"services"`
		DefaultDurationMin int       `json:"default_duration_min"`
	}{true, m.setup.Windows, m.setup.Timezone, from.Format(dateLayout), until.Format(dateLayout), m.setup.Services, m.setup.DefaultDurationMin}
}

// bookingInvalid is BookingInvalid.
type bookingInvalid struct {
	OK            bool         `json:"ok"`
	Error         string       `json:"error"`
	Message       string       `json:"message"`
	Errors        []fieldError `json:"errors,omitempty"`
	Windows       []window     `json:"windows,omitempty"`
	BookableFrom  string       `json:"bookable_from,omitempty"`
	BookableUntil string       `json:"bookable_until,omitempty"`
}

// bookingFields are the booking's string fields: a lead's and the visit's.
var bookingFields = append(append([]field(nil), leadFields...),
	field{"zip", true, 5, 5}, field{"date", true, 0, 0}, field{"window", true, 0, 5},
	field{"worker", false, 0, 64}, field{"backup", false, 0, 64}, field{"address", false, 0, 300})

// createBooking is POST /bookings.
func (m *Mock) createBooking(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, maxLeadBody+1))
	var obj map[string]any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&obj); err != nil || obj == nil {
		writeJSON(w, http.StatusUnprocessableEntity, bookingInvalid{Error: "invalid_booking", Message: "Send a JSON object: the lead's fields plus date, window and zip.",
			Errors: []fieldError{{Field: "body", Message: "Input should be a valid dictionary"}}})
		return
	}
	// zip is in lead fields too (up to 10): a booking's rules replace it.
	fields := make([]field, 0, len(bookingFields))
	for _, f := range bookingFields {
		if f.name == "zip" && !f.required {
			continue
		}
		fields = append(fields, f)
	}
	errs := validateLead(obj, fields)
	str := func(k string) string { s, _ := obj[k].(string); return s }
	date, dateErr := time.Parse(dateLayout, str("date"))
	if str("date") != "" && dateErr != nil {
		errs = append(errs, fieldError{Field: "date", Message: "Input should be a valid date in the format YYYY-MM-DD"})
	}
	if len(errs) > 0 {
		writeJSON(w, http.StatusUnprocessableEntity, bookingInvalid{Error: "invalid_booking", Message: "Fix the fields listed in errors.", Errors: errs})
		return
	}
	zip := str("zip")
	if strings.Trim(zip, "0123456789") != "" || zip == "00000" {
		writeJSON(w, http.StatusUnprocessableEntity, bookingInvalid{Error: "unknown_zip", Message: "Not a US ZIP code we know."})
		return
	}
	win, ok := m.findWindow(str("window"))
	if !ok {
		writeJSON(w, http.StatusUnprocessableEntity, bookingInvalid{Error: "unknown_window", Message: "Use one of windows[].start.", Windows: m.setup.Windows})
		return
	}
	from, until := m.bookableDays()
	if date.Before(from) || date.After(until) {
		writeJSON(w, http.StatusUnprocessableEntity, bookingInvalid{Error: "date_not_bookable",
			Message:      fmt.Sprintf("Book between %s and %s.", from.Format(dateLayout), until.Format(dateLayout)),
			BookableFrom: from.Format(dateLayout), BookableUntil: until.Format(dateLayout)})
		return
	}
	var worker, backup *person
	for _, p := range []struct {
		key string
		to  **person
	}{{"worker", &worker}, {"backup", &backup}} {
		id := str(p.key)
		if id == "" {
			continue
		}
		name, ok := m.setup.people[id]
		if !ok {
			writeError(w, http.StatusNotFound, "not_found", "No such person on this website.")
			return
		}
		*p.to = &person{ID: id, Name: name}
	}
	b := bookingJSON{Status: "requested", Date: date.Format(dateLayout), Window: win, Worker: worker, Backup: backup, Service: m.findService(str("service")), Zip: zip}
	test := false
	if t, ok := obj["test"].(bool); ok {
		test = t
	}
	submission := str("submission_id")

	m.mu.Lock()
	defer m.mu.Unlock()
	if id, ok := m.bySubmission[submission]; ok && submission != "" && !test {
		writeJSON(w, http.StatusOK, bookingAccepted{OK: true, Duplicate: ptr(true), Booking: m.bookings[id].bookingJSON, Warnings: []string{}})
		return
	}
	if worker != nil && m.taken(worker.ID, b.Date, win.Start) {
		writeJSON(w, http.StatusConflict, struct {
			OK           bool              `json:"ok"`
			Error        string            `json:"error"`
			Message      string            `json:"message"`
			Alternatives []alternativeSlot `json:"alternatives"`
		}{false, "slot_taken", "This window is no longer available. Offer one of `alternatives`.", m.alternatives(worker.ID, date, win.Start, until)})
		return
	}
	warnings := leadWarnings(obj)
	if backup != nil && m.taken(backup.ID, b.Date, win.Start) {
		b.Backup = nil
		warnings = append(warnings, "backup_unavailable")
	}
	if test {
		writeJSON(w, http.StatusOK, bookingAccepted{OK: true, Test: ptr(true), Booking: b, Warnings: warnings})
		return
	}
	m.seq++
	id := bookingID(m.seq)
	b.ID = &id
	m.bookings[id] = &booking{b}
	if submission != "" {
		m.bySubmission[submission] = id
	}
	writeJSON(w, http.StatusOK, bookingAccepted{OK: true, Duplicate: ptr(false), Booking: b, Warnings: warnings})
}

// bookingAccepted is BookingAccepted.
type bookingAccepted struct {
	OK        bool        `json:"ok"`
	Duplicate *bool       `json:"duplicate,omitempty"`
	Test      *bool       `json:"test,omitempty"`
	Booking   bookingJSON `json:"booking"`
	Warnings  []string    `json:"warnings"`
}

// alternativeSlot is AlternativeSlot.
type alternativeSlot struct {
	Date   string `json:"date"`
	Window window `json:"window"`
}

func (m *Mock) findWindow(start string) (window, bool) {
	for _, w := range m.setup.Windows {
		if w.Start == start {
			return w, true
		}
	}
	return window{}, false
}

// findService is the service by name (any case), or the company's first one.
func (m *Mock) findService(name string) service {
	for _, s := range m.setup.Services {
		if s.Name != nil && strings.EqualFold(*s.Name, name) {
			return s
		}
	}
	if len(m.setup.Services) > 0 {
		return m.setup.Services[0]
	}
	return service{DurationMin: m.setup.DefaultDurationMin}
}

// taken reports whether person holds a requested or confirmed booking in the window.
// The caller holds m.mu.
func (m *Mock) taken(id, date, start string) bool {
	for _, b := range m.bookings {
		if b.Status != "requested" && b.Status != "confirmed" || b.Date != date || b.Window.Start != start {
			continue
		}
		if (b.Worker != nil && b.Worker.ID == id) || (b.Backup != nil && b.Backup.ID == id) {
			return true
		}
	}
	return false
}

// alternatives are the person's nearest open windows from the requested day, soonest
// first (up to three). The caller holds m.mu.
func (m *Mock) alternatives(id string, from time.Time, after string, until time.Time) []alternativeSlot {
	out := []alternativeSlot{}
	windows := append([]window(nil), m.setup.Windows...)
	sort.Slice(windows, func(i, j int) bool { return windows[i].Start < windows[j].Start })
	for d := from; !d.After(until) && len(out) < 3; d = d.AddDate(0, 0, 1) {
		for _, w := range windows {
			if d.Equal(from) && w.Start <= after {
				continue
			}
			if !m.taken(id, d.Format(dateLayout), w.Start) {
				out = append(out, alternativeSlot{Date: d.Format(dateLayout), Window: w})
				if len(out) == 3 {
					break
				}
			}
		}
	}
	return out
}

// bookingID is an id like the API's: b<number>-<16 letters and digits>.
func bookingID(n int) string {
	const chars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	h := fnv.New64a()
	fmt.Fprintf(h, "booking-%d", n)
	x := h.Sum64()
	var b strings.Builder
	fmt.Fprintf(&b, "b%d-", n)
	for i := 0; i < 16; i++ {
		b.WriteByte(chars[x%uint64(len(chars))])
		x = x/uint64(len(chars)) ^ uint64(i+1)*0x9E3779B97F4A7C15
	}
	return b.String()
}

func (m *Mock) getBooking(w http.ResponseWriter, id string) {
	m.mu.Lock()
	b, ok := m.bookings[id]
	var out bookingJSON
	if ok {
		out = b.bookingJSON
	}
	m.mu.Unlock()
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "No such booking on this website.")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		OK      bool        `json:"ok"`
		Booking bookingJSON `json:"booking"`
	}{true, out})
}

// cancelBooking is POST /bookings/{id}/cancel: a requested booking is cancelled; a
// confirmed one is a call to the business (409 already_confirmed).
func (m *Mock) cancelBooking(w http.ResponseWriter, id string) {
	m.mu.Lock()
	b, ok := m.bookings[id]
	if !ok {
		m.mu.Unlock()
		writeError(w, http.StatusNotFound, "not_found", "No such booking on this website.")
		return
	}
	if b.Status == "confirmed" {
		m.mu.Unlock()
		writeJSON(w, http.StatusConflict, struct {
			OK      bool   `json:"ok"`
			Error   string `json:"error"`
			Message string `json:"message"`
		}{false, "already_confirmed", "The visit is scheduled: cancelling it is a call to the business."})
		return
	}
	if b.Status == "requested" {
		b.Status = "cancelled"
	}
	out := b.bookingJSON
	m.mu.Unlock()
	writeJSON(w, http.StatusOK, struct {
		OK      bool        `json:"ok"`
		Booking bookingJSON `json:"booking"`
	}{true, out})
}

// ErrNoBooking is returned by Confirm and Decline for an id the mock has not booked.
var ErrNoBooking = errors.New("clickguard: no such booking")

// Confirm plays the team scheduling a requested booking: the day (empty: the requested
// one), the arrival time (HH:MM; empty: the window's start) and the crew (empty: the
// person booked, if any).
func (m *Mock) Confirm(id, date, arrival string, names ...string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.bookings[id]
	if !ok {
		return ErrNoBooking
	}
	if date == "" {
		date = b.Date
	}
	if arrival == "" {
		arrival = b.Window.Start
	}
	if len(names) == 0 && b.Worker != nil {
		names = []string{b.Worker.Name}
	}
	b.Status = "confirmed"
	b.Confirmed = &crew{Date: date, Arrival: arrival, Crew: append([]string{}, names...)}
	return nil
}

// Decline plays the team declining a booking: the team will contact the customer.
func (m *Mock) Decline(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.bookings[id]
	if !ok {
		return ErrNoBooking
	}
	b.Status, b.Confirmed = "declined", nil
	return nil
}
