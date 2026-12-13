package quicklaunch

import (
	"fmt"
	"strings"
)

// HardwareGuess is the static "Guess" result (SPEC §11.4). Source is always "guessed".
type HardwareGuess struct {
	MinOS        string   `json:"minOS"`
	Archs        []string `json:"archs"`
	AppleSilicon bool     `json:"appleSiliconOnly"`
	GPU          string   `json:"gpu"` // none | metal
	NeuralEngine bool     `json:"neuralEngine"`
	MinRAMMB     int      `json:"minRamMB"`
	MinDiskMB    int      `json:"minDiskMB"`
	Source       string   `json:"source"`
	Confidence   string   `json:"confidence"` // always "low" for RAM; minOS/archs are read from the binary
	Notes        []string `json:"notes"`
}

var gpuLibs = []string{"Metal.framework", "MetalKit.framework", "MetalPerformanceShaders.framework", "SceneKit.framework", "SpriteKit.framework", "RealityKit.framework", "GameController.framework"}

func hasLib(libs []string, name string) bool {
	for _, l := range libs {
		if strings.Contains(l, "/"+name+"/") || strings.HasSuffix(l, "/"+name) {
			return true
		}
	}
	return false
}

// Guess infers requirements from an inspection report. What is read from the binary (minimum macOS,
// architectures, linked frameworks) is reliable; RAM is a crude rule of thumb and says so.
func Guess(r *Report) HardwareGuess {
	g := HardwareGuess{Source: "guessed", Confidence: "low", GPU: "none", Archs: append([]string{}, r.Archs...)}
	// minimum macOS: the highest of every slice's minos and the plist value
	var best uint32
	if r.MainExec != nil {
		for _, s := range r.MainExec.Slices {
			if v, ok := ParseVersion(s.MinOS); ok && v > best {
				best = v
				g.Notes = append(g.Notes, fmt.Sprintf("minimum macOS %s from the %s slice's load commands", s.MinOS, s.Arch))
			}
		}
	}
	if v, ok := ParseVersion(r.PlistMinOS); ok && v > best {
		best = v
		g.Notes = append(g.Notes, "minimum macOS from LSMinimumSystemVersion in Info.plist")
	}
	if best != 0 {
		g.MinOS = versionString(best)
	}
	hasArm, hasX := false, false
	for _, a := range r.Archs {
		if a == "arm64" || a == "arm64e" {
			hasArm = true
		}
		if a == "x86_64" {
			hasX = true
		}
	}
	g.AppleSilicon = hasArm && !hasX
	if g.AppleSilicon {
		g.Notes = append(g.Notes, "no x86_64 slice: Apple silicon only")
	}
	for _, n := range gpuLibs[:5] {
		if hasLib(r.Frameworks, n) {
			g.GPU = "metal"
			g.Notes = append(g.Notes, "links "+n+": GPU (Metal) required")
			break
		}
	}
	if hasLib(r.Frameworks, "CoreML.framework") || hasLib(r.Frameworks, "Vision.framework") {
		g.NeuralEngine = true
		g.Notes = append(g.Notes, "links CoreML/Vision: may use the Neural Engine (hint only)")
	}
	// Disk: installed size plus 25% headroom, at least 50 MB
	mb := int(r.Bytes>>20) + 1
	g.MinDiskMB = mb + mb/4
	if g.MinDiskMB < 50 {
		g.MinDiskMB = 50
	}
	g.Notes = append(g.Notes, fmt.Sprintf("disk: bundle is %d MB; headroom 25%%, minimum 50 MB", mb))
	// RAM: rule of thumb. 2 GB base; +2 GB for Metal; +2 GB for a bundled heavy runtime; +2 GB if the bundle is over 1 GiB.
	ram := 2048
	if g.GPU == "metal" {
		ram += 2048
	}
	if len(r.Runtimes) > 0 {
		ram += 2048
		g.Notes = append(g.Notes, "bundled runtime ("+strings.Join(r.Runtimes, ", ")+"): +2 GB")
	}
	if r.Bytes > 1<<30 {
		ram += 2048
	}
	g.MinRAMMB = ram
	g.Notes = append(g.Notes, "RAM is a rule of thumb (2 GB base, +2 GB each for Metal, bundled runtime, bundle over 1 GiB), not a measurement")
	return g
}
