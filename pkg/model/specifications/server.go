package specifications

// Servers offered by an analysis center (the servers list in centers/*.yaml).
// Python: specifications/remote.

// Server is one endpoint offered by a center.
type Server struct {
	// ID names the server within its center, such as "cddis_ftps".
	ID string `yaml:"id"`
	// Name is the server's full name.
	Name string `yaml:"name"`
	// Hostname is the server's address as a URL, such as
	// "ftp://gdc.cddis.eosdis.nasa.gov" or "s3://bucket?region=us-east-1".
	Hostname string `yaml:"hostname"`
	// Protocol is how the server is reached: "ftp", "ftps", "sftp", "http",
	// "https", "s3" or "file". It wins over the scheme in Hostname.
	Protocol string `yaml:"protocol"`
	// Auth is true when the server refuses anonymous access. YAML key:
	// auth_required.
	Auth bool `yaml:"auth_required"`
	// MaxConns is the most connections to hold open to the server at once.
	// Zero means the spec declares none.
	MaxConns int `yaml:"max_connections"`
	// Listing is false for a server that cannot list its directories, such
	// as an HTTP API with no index pages. Files on it are looked for by exact
	// name. Nil, the key being absent, means it can.
	Listing *bool `yaml:"listing"`
	// Desc is free text for people.
	Desc string `yaml:"description"`
	// Pos is where the server's list item sits in its file.
	Pos Pos `yaml:"-"`
}
