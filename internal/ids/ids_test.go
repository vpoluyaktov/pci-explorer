package ids

import (
	"strings"
	"testing"
)

const sample = `# comment
1234  Acme
	0001  Widget
		1234 0002  Widget Pro
C 02  Network controller
	00  Ethernet controller
AT 0100  USB Undefined
	0001  Not a product
`

func TestParse(t *testing.T) {
	db, err := Parse(strings.NewReader(sample))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct{ name, got, want string }{
		{"vendor", db.Vendor("1234"), "Acme"},
		{"product", db.Product("1234", "0001"), "Widget"},
		{"unknown product", db.Product("1234", "0002"), ""},
		{"subclass", db.Class("020000"), "Ethernet controller"},
		{"class fallback", db.Class("0280"), "Network controller"},
		{"unknown class", db.Class("ff"), ""},
		{"empty class", db.Class(""), ""},
		{"other sections ignored", db.Product("1234", "0100"), ""},
	}
	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%s = %q, want %q", tt.name, tt.got, tt.want)
		}
	}
	if _, err := Parse(strings.NewReader("")); err == nil {
		t.Error("empty input: want error")
	}
}

func TestEmbedded(t *testing.T) {
	pci, err := EmbeddedPCI()
	if err != nil {
		t.Fatal(err)
	}
	if got := pci.Vendor("8086"); got != "Intel Corporation" {
		t.Errorf("pci vendor = %q", got)
	}
	usb, err := EmbeddedUSB()
	if err != nil {
		t.Fatal(err)
	}
	if got := usb.Vendor("1d6b"); got != "Linux Foundation" {
		t.Errorf("usb vendor = %q", got)
	}
	if got := usb.Class("09"); got != "Hub" {
		t.Errorf("usb class = %q", got)
	}
}
