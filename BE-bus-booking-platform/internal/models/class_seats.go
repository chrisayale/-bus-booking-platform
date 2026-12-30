package models

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Every class of a boat has its own seats, numbered from 1 behind a short prefix taken
// from the class name: ECO-1, BIZ-1, VIP-1. The website, the counter and the WhatsApp
// bot all use these numbers, so one physical seat has a single name.

// seatPrefixes gives each class of one boat a distinct prefix. Older classes keep theirs
// when a class with a similar name is added: VIP, then VIP2.
func seatPrefixes(classes []Class) map[string]string {
	byAge := append([]Class(nil), classes...)
	sort.Slice(byAge, func(a, b int) bool {
		if !byAge[a].CreatedAt.Equal(byAge[b].CreatedAt) {
			return byAge[a].CreatedAt.Before(byAge[b].CreatedAt)
		}
		return byAge[a].ID < byAge[b].ID
	})

	prefixes := map[string]string{}
	taken := map[string]bool{}
	for _, class := range byAge {
		base := seatPrefix(class.Name)
		prefix := base
		for n := 2; taken[prefix]; n++ {
			prefix = fmt.Sprintf("%s%d", base, n)
		}
		taken[prefix] = true
		prefixes[class.ID] = prefix
	}
	return prefixes
}

// seatPrefix is made of the first three letters of a name, without accents.
func seatPrefix(name string) string {
	var prefix []rune
	for _, r := range norm.NFD.String(strings.ToUpper(name)) {
		if r < unicode.MaxASCII && unicode.IsLetter(r) && len(prefix) < 3 {
			prefix = append(prefix, r)
		}
	}
	switch string(prefix) {
	case "":
		return "CL"
	case "BUS": // Business: a seat called BUS-1 would be confusing on a boat
		return "BIZ"
	}
	return string(prefix)
}

// fillSeats lists the seats of a class still free, given the seat numbers in use.
func (c *Class) fillSeats(prefix string, used map[string]bool) {
	c.SeatPrefix = prefix
	c.FreeSeats = []string{}
	for n := 1; n <= c.TotalSeats; n++ {
		if seat := fmt.Sprintf("%s-%d", prefix, n); !used[seat] {
			c.FreeSeats = append(c.FreeSeats, seat)
		}
	}
	// Tickets sold before seats were numbered by class have other numbers but still
	// count, so there can be more free numbers than seats left. Never the reverse.
	c.AvailableSeats = min(c.AvailableSeats, len(c.FreeSeats))
}

// Seat returns the full number of a seat of this class. It accepts "VIP-3", "vip-3" and
// plain "3", and reports whether the class has such a seat.
func (c Class) Seat(input string) (string, bool) {
	number := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(input)), c.SeatPrefix+"-")
	n := 0
	for _, r := range number {
		if r < '0' || r > '9' || n > c.TotalSeats {
			return "", false
		}
		n = n*10 + int(r-'0')
	}
	if n < 1 || n > c.TotalSeats {
		return "", false
	}
	return fmt.Sprintf("%s-%d", c.SeatPrefix, n), true
}
