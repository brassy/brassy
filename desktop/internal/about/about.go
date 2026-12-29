// Package about shows the standard macOS About panel.
package about

// Info is what the panel shows. Build stands in brackets after Version.
type Info struct {
	Name, Version, Build string
	Summary, Link        string
	Copyright            string
	Icon                 []byte // an encoded image
}
