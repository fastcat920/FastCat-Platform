package remote

import "slices"

const PanelDeployment = "panel"

// Managed retains withdrawals, preventing an older config from reviving them.
type Catalog struct {
	Revision int64     `json:"revision"`
	Managed  []string  `json:"managed"`
	Releases []Release `json:"releases"`
}

func (c Catalog) Owns(platform string) bool { return slices.Contains(c.Managed, platform) }
func (c Catalog) Validate() error {
	if err := c.ValidateDraft(); err != nil {
		return err
	}
	for _, r := range c.Releases {
		if r.Desktop != nil && r.Desktop.AutoInstall {
			if len(r.Proofs) != len(r.Artifacts) {
				return ErrInvalid
			}
			for _, a := range r.Artifacts {
				p, ok := r.Proofs[a.Arch]
				if !ok || !p.wellFormed(r.Platform) || p.Signature == "" {
					return ErrInvalid
				}
			}
		}
	}
	return nil
}
func (c Catalog) ValidateDraft() error {
	if c.Revision < 0 || len(c.Managed) > len(formats) || len(c.Releases) > len(c.Managed) || c.Releases == nil || c.Managed == nil || (c.Revision == 0) != (len(c.Managed) == 0) {
		return ErrInvalid
	}
	for i, p := range c.Managed {
		if formats[p] == "" || slices.Contains(c.Managed[:i], p) {
			return ErrInvalid
		}
	}
	for _, r := range c.Releases {
		if !c.Owns(r.Platform) || r.Build > 2100000000 {
			return ErrInvalid
		}
	}
	return validateReleases(c.Releases)
}
