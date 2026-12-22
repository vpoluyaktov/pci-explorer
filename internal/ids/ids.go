// Package ids resolves PCI and USB numeric identifiers to names using the
// pci.ids and usb.ids databases.
//
// The embedded copies in data/ are unmodified gzip archives of the databases
// shipped by Debian/Ubuntu, licence headers included. pci.ids is offered under
// GPL-2.0-or-later or the 3-clause BSD licence; this project uses it under the
// BSD option. usb.ids comes from http://www.linux-usb.org/usb-ids.html and is
// distributed by Debian under GPL-2.0-or-later or the 3-clause BSD licence.
package ids

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed" // embeds the fallback databases
	"fmt"
	"io"
	"strings"
)

//go:embed data/pci.ids.gz
var embeddedPCI []byte

//go:embed data/usb.ids.gz
var embeddedUSB []byte

// DB is a parsed pci.ids or usb.ids database.
type DB struct {
	vendors    map[string]string
	products   map[string]string // vendor+product
	subsystems map[string]string // vendor+product+subvendor+subproduct
	classes    map[string]string // 2, 4 or 6 hex digits
}

// EmbeddedPCI returns the database compiled into the binary.
func EmbeddedPCI() (*DB, error) { return parseGzip(embeddedPCI) }

// EmbeddedUSB returns the database compiled into the binary.
func EmbeddedUSB() (*DB, error) { return parseGzip(embeddedUSB) }

func parseGzip(data []byte) (*DB, error) {
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("open embedded ids: %w", err)
	}
	db, err := Parse(zr)
	if err != nil {
		return nil, err
	}
	if err := zr.Close(); err != nil {
		return nil, fmt.Errorf("close embedded ids: %w", err)
	}
	return db, nil
}

// Parse reads a database in pci.ids format.
func Parse(r io.Reader) (*DB, error) {
	db := &DB{
		vendors:    map[string]string{},
		products:   map[string]string{},
		subsystems: map[string]string{},
		classes:    map[string]string{},
	}
	var vendor, product, class, subclass string
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := sc.Text()
		body := strings.TrimLeft(line, "\t")
		depth := len(line) - len(body)
		if body == "" || strings.HasPrefix(body, "#") {
			continue
		}
		key, name, ok := strings.Cut(body, "  ")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		switch depth {
		case 0:
			vendor, product, class, subclass = "", "", "", ""
			if code, found := strings.CutPrefix(key, "C "); found {
				class = code
				db.classes[class] = name
			} else if isHex4(key) {
				vendor = key
				db.vendors[vendor] = name
			}
		case 1:
			switch {
			case vendor != "":
				product = key
				db.products[vendor+product] = name
			case class != "":
				subclass = key
				db.classes[class+subclass] = name
			}
		case 2:
			switch {
			case vendor != "" && product != "":
				if sv, sp, found := strings.Cut(key, " "); found {
					db.subsystems[vendor+product+sv+sp] = name
				}
			case class != "" && subclass != "":
				db.classes[class+subclass+key] = name
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read ids: %w", err)
	}
	if len(db.vendors) == 0 {
		return nil, fmt.Errorf("read ids: no vendors found")
	}
	return db, nil
}

func isHex4(s string) bool {
	return len(s) == 4 && strings.Trim(s, "0123456789abcdef") == ""
}

// Vendor returns the vendor name or "".
func (db *DB) Vendor(vendor string) string { return db.vendors[vendor] }

// Product returns the product name or "".
func (db *DB) Product(vendor, product string) string { return db.products[vendor+product] }

// Class returns the most specific name for a class code of 2, 4 or 6 hex
// digits, or "".
func (db *DB) Class(code string) string {
	// The programming interface name alone ("Normal decode") says too little,
	// so the lookup starts at the subclass.
	if len(code) > 4 {
		code = code[:4]
	}
	for len(code) >= 2 {
		if name := db.classes[code]; name != "" {
			return name
		}
		code = code[:len(code)-2]
	}
	return ""
}
