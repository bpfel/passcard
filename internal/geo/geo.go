// Package geo turns an IP address into a rough place ("Zürich, CH") using
// an optional local MaxMind-format database (GeoLite2 or DB-IP Lite, city
// or country). Nothing is looked up online.
package geo

import (
	"net"

	"github.com/oschwald/maxminddb-golang"
)

// DB is a place lookup. A nil *DB answers "".
type DB struct{ r *maxminddb.Reader }

// Open loads the database at path; an empty path returns nil.
func Open(path string) (*DB, error) {
	if path == "" {
		return nil, nil
	}
	r, err := maxminddb.Open(path)
	if err != nil {
		return nil, err
	}
	return &DB{r: r}, nil
}

type record struct {
	City struct {
		Names map[string]string `maxminddb:"names"`
	} `maxminddb:"city"`
	Country struct {
		ISOCode string `maxminddb:"iso_code"`
	} `maxminddb:"country"`
}

// Place returns "City, CC", "CC" or "".
func (d *DB) Place(ip string) string {
	if d == nil {
		return ""
	}
	addr := net.ParseIP(ip)
	if addr == nil || addr.IsPrivate() || addr.IsLoopback() {
		return ""
	}
	var rec record
	if err := d.r.Lookup(addr, &rec); err != nil {
		return ""
	}
	city := rec.City.Names["en"]
	switch {
	case city != "" && rec.Country.ISOCode != "":
		return city + ", " + rec.Country.ISOCode
	case rec.Country.ISOCode != "":
		return rec.Country.ISOCode
	}
	return city
}

// Close releases the database.
func (d *DB) Close() error {
	if d == nil {
		return nil
	}
	return d.r.Close()
}
