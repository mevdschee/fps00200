package mafp

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// USB IDs of the MicroarrayTechnology sensor in the Feintech FPS00200.
const (
	VendorID  = 0x3274
	ProductID = 0x8012
)

// Info describes a connected reader.
type Info struct {
	Path         string // /dev/bus/usb/BBB/DDD
	Manufacturer string
	Product      string
	Serial       string
}

// Discover lists the connected readers. It only reads sysfs, so it needs no
// access to the device nodes.
func Discover() ([]Info, error) {
	return discover("/sys/bus/usb/devices")
}

func discover(root string) ([]Info, error) {
	dirs, err := filepath.Glob(filepath.Join(root, "*"))
	if err != nil {
		return nil, err
	}
	var out []Info
	for _, dir := range dirs {
		attr := func(name string) string {
			b, _ := os.ReadFile(filepath.Join(dir, name))
			return strings.TrimSpace(string(b))
		}
		if attr("idVendor") != fmt.Sprintf("%04x", VendorID) || attr("idProduct") != fmt.Sprintf("%04x", ProductID) {
			continue
		}
		bus, err1 := strconv.Atoi(attr("busnum"))
		dev, err2 := strconv.Atoi(attr("devnum"))
		if err1 != nil || err2 != nil {
			continue
		}
		out = append(out, Info{
			Path:         fmt.Sprintf("/dev/bus/usb/%03d/%03d", bus, dev),
			Manufacturer: attr("manufacturer"),
			Product:      attr("product"),
			Serial:       attr("serial"),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}
