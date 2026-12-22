package collect

import (
	"errors"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/vpoluyaktov/pci-explorer/internal/model"
)

type alias struct {
	pattern, module string
	builtin         bool
}

type moduleIndex struct {
	aliases   []alias
	known     bool // modules.alias was read
	builtin   map[string]bool
	loaded    map[string]bool
	blacklist map[string]string // module -> source
}

// modName normalises a module name: '-' and '_' are equivalent.
func modName(s string) string { return strings.ReplaceAll(s, "-", "_") }

func loadModules(r rootFS, release string, warn func(string, error)) *moduleIndex {
	m := &moduleIndex{builtin: map[string]bool{}, loaded: map[string]bool{}, blacklist: map[string]string{}}
	read := func(name string) []byte {
		data, err := r.ReadFile(name)
		if err != nil {
			warn(name, err)
		}
		return data
	}

	dir := "lib/modules/" + release
	if release != "" {
		data := read(dir + "/modules.alias")
		m.known = len(data) > 0
		for line := range strings.Lines(string(data)) {
			f := strings.Fields(line)
			if len(f) == 3 && f[0] == "alias" && busAlias(f[1]) {
				m.aliases = append(m.aliases, alias{pattern: f[1], module: modName(f[2])})
			}
		}
		for line := range strings.Lines(string(read(dir + "/modules.builtin"))) {
			if line = strings.TrimSpace(line); line != "" {
				m.builtin[modName(strings.TrimSuffix(path.Base(line), ".ko"))] = true
			}
		}
		for rec := range strings.SplitSeq(string(read(dir+"/modules.builtin.modinfo")), "\x00") {
			key, value, ok := strings.Cut(rec, "=")
			if module, isAlias := strings.CutSuffix(key, ".alias"); ok && isAlias && busAlias(value) {
				m.aliases = append(m.aliases, alias{pattern: value, module: modName(module), builtin: true})
			}
		}
	}

	for line := range strings.Lines(string(read("proc/modules"))) {
		if f := strings.Fields(line); len(f) > 0 {
			m.loaded[modName(f[0])] = true
		}
	}
	m.loadBlacklist(r, warn)
	return m
}

func busAlias(s string) bool {
	return strings.HasPrefix(s, "pci:") || strings.HasPrefix(s, "usb:")
}

func (m *moduleIndex) loadBlacklist(r rootFS, warn func(string, error)) {
	seen := map[string]bool{}
	// Earlier directories override files of the same name in later ones.
	for _, dir := range []string{"etc/modprobe.d", "run/modprobe.d", "lib/modprobe.d", "usr/lib/modprobe.d"} {
		names, err := r.ReadDir(dir)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				warn(dir, err)
			}
			continue
		}
		for _, name := range names {
			if !strings.HasSuffix(name, ".conf") || seen[name] {
				continue
			}
			seen[name] = true
			file := dir + "/" + name
			data, err := r.ReadFile(file)
			if err != nil {
				warn(file, err)
				continue
			}
			for line := range strings.Lines(string(data)) {
				f := strings.Fields(line)
				blocked := len(f) >= 2 && f[0] == "blacklist" ||
					len(f) >= 3 && f[0] == "install" && slices.Contains([]string{"/bin/false", "/bin/true", "/usr/bin/false", "/usr/bin/true"}, f[2])
				if blocked {
					m.addBlacklist(f[1], "/"+file)
				}
			}
		}
	}
	data, err := r.ReadFile("proc/cmdline")
	if err != nil {
		warn("proc/cmdline", err)
		return
	}
	for _, arg := range strings.Fields(string(data)) {
		key, value, ok := strings.Cut(arg, "=")
		if ok && (modName(key) == "module_blacklist" || modName(key) == "modprobe.blacklist") {
			for name := range strings.SplitSeq(value, ",") {
				m.addBlacklist(name, "kernel command line")
			}
		}
	}
}

func (m *moduleIndex) addBlacklist(name, source string) {
	if name = modName(name); name != "" && m.blacklist[name] == "" {
		m.blacklist[name] = model.Clean(source)
	}
}

// match returns the modules whose alias patterns match modalias.
func (m *moduleIndex) match(modalias string) []model.ModuleMatch {
	if modalias == "" {
		return nil
	}
	var out []model.ModuleMatch
	seen := map[string]bool{}
	for _, a := range m.aliases {
		if seen[a.module] {
			continue
		}
		// A malformed pattern is an error from path.Match and matches nothing.
		if ok, err := path.Match(a.pattern, modalias); err != nil || !ok {
			continue
		}
		seen[a.module] = true
		out = append(out, model.ModuleMatch{
			Name:            model.Clean(a.module),
			Loaded:          m.loaded[a.module],
			Builtin:         a.builtin || m.builtin[a.module],
			Blacklisted:     m.blacklist[a.module] != "",
			BlacklistSource: m.blacklist[a.module],
		})
	}
	slices.SortFunc(out, func(a, b model.ModuleMatch) int { return strings.Compare(a.Name, b.Name) })
	return out
}
