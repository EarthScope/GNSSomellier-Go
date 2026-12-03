package specifications

// Servers offered by an analysis center (the servers list in centers/*.yaml).
// Python: specifications/remote.

// Server is one endpoint offered by a center.
type Server struct {
	ID       string `yaml:"id"`
	Name     string `yaml:"name"`
	Hostname string `yaml:"hostname"`
	Protocol string `yaml:"protocol"`
	Auth     bool   `yaml:"auth_required"`
	// MaxConns is the most connections to hold open to the server at once.
	// Zero means the spec declares none.
	MaxConns int    `yaml:"max_connections"`
	Desc     string `yaml:"description"`
	// Pos is where the server's list item sits in its file.
	Pos Pos `yaml:"-"`
}
