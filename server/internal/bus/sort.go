package bus

import "sort"

// sortLeases orders leases oldest first, by id where two were granted at the same instant, so a snapshot reads the same every time.
func sortLeases(l []Lease) {
	sort.Slice(l, func(i, j int) bool {
		if l[i].Granted.Equal(l[j].Granted) {
			return l[i].ID < l[j].ID
		}
		return l[i].Granted.Before(l[j].Granted)
	})
}
