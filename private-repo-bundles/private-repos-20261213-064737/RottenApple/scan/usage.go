package scan

import (
	"context"
	"errors"

	"rottenapple/services"
)

// ServiceUsageScanner compares what the manifest declares with what the files actually refer to
// (SPEC §9.5 layer 1/2, §13.2 stage 10). A service whose launcher method names appear in the
// payload but is not declared is a HIGH finding (the manifest is signed, so an undeclared use is
// either a mistake or an attempt to use a service that was never unlocked). A declared service
// with no evidence is info only. Like every string scan it is evaded by building the names at run
// time; the runtime launcher check (not built) is what really enforces this.
type ServiceUsageScanner struct{}

func (ServiceUsageScanner) Name() string { return "service-usage" }

func (ServiceUsageScanner) Scan(ctx context.Context, t *Target) ([]Finding, error) {
	if t.Manifest == nil {
		return nil, errors.New("service-usage: no manifest in the target")
	}
	declared := t.Manifest.ServiceIDs()
	sc := services.NewScanner()
	partial := false
	for i := range t.Files {
		if i%64 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		sc.ScanBytes(t.Files[i].Path, t.Files[i].Head)
		partial = partial || t.Files[i].Truncated
	}
	var out []Finding
	for _, f := range sc.Undeclared(declared) {
		out = append(out, Finding{Code: "service.undeclared", Severity: High, Path: f.File,
			Message: "uses service " + f.Service + " (found " + f.Marker + ") but the manifest does not declare it"})
	}
	used := map[string]bool{}
	for _, f := range sc.Used() {
		used[f.Service] = true
	}
	for _, id := range declared {
		if !used[id] {
			msg := "declares service " + id + " but no use of it was found"
			if partial {
				msg += " (some files were only partly scanned)"
			}
			out = append(out, Finding{Code: "service.unused", Severity: Info, Message: msg})
		}
	}
	return out, nil
}
