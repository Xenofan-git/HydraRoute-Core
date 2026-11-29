package api

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"hydraroute.local/core/internal/compiler"
	"hydraroute.local/core/internal/geodata"
)

// DNS uses the existing selected asset only. This helper does not fetch data,
// activate generations, or change the Xray configuration.
func (s *Server) dnsGeoData() []byte {
	dir := strings.TrimSpace(os.Getenv("XRAY_LOCATION_ASSET"))
	if !filepath.IsAbs(dir) {
		return nil
	}
	info, err := os.Lstat(dir)
	if err == nil && info.Mode()&os.ModeSymlink != 0 && s.stateDir != "" && dir == filepath.Join(s.stateDir, "geodata", "current") {
		st := geodata.InspectStore(filepath.Join(s.stateDir, "geodata"))
		if st.Ready && !st.Pending && st.Error == "" {
			info, err = os.Stat(dir)
		}
	}
	if err != nil || !info.IsDir() || info.Mode().Perm()&0002 != 0 {
		return nil
	}
	path := filepath.Join(dir, "geosite.dat")
	info, err = os.Lstat(path)
	const limit = 32 << 20
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0002 != 0 || info.Size() <= 0 || info.Size() > limit {
		return nil
	}
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) || !actual.Mode().IsRegular() || actual.Mode().Perm()&0002 != 0 {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) != actual.Size() || len(data) > limit {
		return nil
	}
	return data
}

func (s *Server) syncDNSRouting(cfg compiler.RoutingConfig) {
	if s.dns == nil {
		return
	}
	if !cfg.Enabled || len(s.dns.Config().RuleDNS) == 0 {
		s.dns.SetRoutingConfig(cfg)
		return
	}
	needs := false
	for _, rule := range cfg.Rules {
		if !rule.AppliesToShared() {
			continue
		}
		for _, value := range compiler.DomainMatchValues(rule) {
			if strings.HasPrefix(value, "geosite:") {
				needs = true
				break
			}
		}
	}
	var data []byte
	if needs {
		data = s.dnsGeoData()
	}
	s.dns.SetRoutingConfigWithGeoData(cfg, data)
}
func (s *Server) reloadDNSRouting() {
	if s.dns == nil || s.routingStore == nil {
		return
	}
	cfg, found, err := s.routingStore.Load()
	if err != nil || !found {
		s.dns.SetRoutingConfig(compiler.RoutingConfig{})
		return
	}
	s.syncDNSRouting(cfg)
}
