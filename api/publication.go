package api

// Document is the complete, offline-signed envelope. Digest confirms the review.
type PublishConfig struct {
	Previous int64  `json:"previous"`
	Document string `json:"document"`
	Digest   string `json:"digest"`
}
type ReleaseTarget struct {
	Platform      string   `json:"platform"`
	Version       string   `json:"version"`
	Build         int64    `json:"build"`
	RequiredBelow int64    `json:"required_below"`
	Rollout       int      `json:"rollout_bps"`
	Artifacts     []string `json:"artifacts"`
}
type Publication struct {
	Revision     int64           `json:"revision"`
	Digest       string          `json:"digest"`
	Issued       int64           `json:"issued"`
	Expires      int64           `json:"expires"`
	API          string          `json:"api"`
	Registration bool            `json:"registration"`
	Support      bool            `json:"support"`
	Latency      string          `json:"latency"`
	Releases     []ReleaseTarget `json:"releases"`
	Published    int64           `json:"published"`
}
type Registry struct {
	Enabled    bool          `json:"enabled"`
	Deployment string        `json:"deployment"`
	Current    int64         `json:"current"`
	Serving    bool          `json:"serving"`
	Entries    []Publication `json:"entries"`
}

// WebDownload contains only the verified, full-release files of one platform.
type WebDownload struct {
	Platform  string        `json:"platform"`
	Version   string        `json:"version"`
	Build     int64         `json:"build"`
	Artifacts []WebArtifact `json:"artifacts"`
}
type WebArtifact struct {
	Arch   string `json:"arch"`
	Format string `json:"format"`
	URL    string `json:"url"`
	Size   int64  `json:"size,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
}
type WebCheck struct {
	Platform      string `json:"platform"`
	Status        string `json:"status"`
	Checked       int64  `json:"checked"`
	PublicVersion string `json:"public_version"`
	PublicBuild   int64  `json:"public_build"`
}
