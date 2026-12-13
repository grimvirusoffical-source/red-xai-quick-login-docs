package connect

// Service describes one connectable service.
type Service struct {
	ID       string `json:"id"`
	Display  string `json:"display"`
	Role     string `json:"role"`     // database | storage
	Required bool   `json:"required"` // RedX is the required database for Rotten Apple apps
	Scheme   string `json:"scheme"`   // URL scheme of the service's own app
	AppID    string `json:"appId"`    // the store listing the launcher installs when the service is missing
	// Consent is the plain wording shown before anything is opened.
	Consent string `json:"consent"`
	// DefaultHost is where the service is expected when no host is given. Empty = must be given.
	DefaultHost string `json:"defaultHost"`
	// GitHub is the fallback download page. The release repositories are private until Josh makes them
	// public, so the link only works for him until then (docs/CONNECT.md).
	GitHub string `json:"github,omitempty"`
	// DependsOn names a service that must be connected first ("" = none).
	DependsOn string `json:"dependsOn,omitempty"`
}

// Services is the registry. The scheme names and app ids are proposals shared with RedX Dev and
// Gendragoon Dev (docs/CONNECT.md); changing one is a one-line edit here and in the store listing.
var Services = map[string]Service{
	"redx": {
		ID: "redx", Display: "RedX", Role: "database", Required: true, Scheme: "redx", AppID: "com.redxai.redx",
		Consent:     "Let Rotten Apple use your RedX host as its database? It will be able to read and change everything in the database it is given. It cannot see your other databases or manage keys.",
		DefaultHost: "http://127.0.0.1:7777",
		GitHub:      "https://github.com/grimvirusoffical-source/RedX/releases/latest",
	},
	"gendragoon": {
		ID: "gendragoon", Display: "Gendragoon", Role: "storage", Required: false, Scheme: "gendragoon", AppID: "com.gendragoon.app",
		Consent:   "Let Rotten Apple store its build and media files in your Gendragoon storage? Files are encrypted before they leave your RedX host. Your database records stay on your RedX host.",
		GitHub:    "https://github.com/grimvirusoffical-source/Gendragoon-Releases/releases",
		DependsOn: "redx", // Gendragoon's credential is held by the RedX host, not by Rotten Apple (joint design 2.7, row 6b)
	},
}

// Lookup returns a registered service.
func Lookup(id string) (Service, bool) { s, ok := Services[id]; return s, ok }

// Ordered lists the services in display order.
func Ordered() []Service { return []Service{Services["redx"], Services["gendragoon"]} }
