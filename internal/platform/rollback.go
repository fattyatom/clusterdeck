package platform

import "time"

// RollbackPlan is what the rollback dialog asks, for an app of any platform.
// Every choice and warning is worked out here, so the page only shows them.
type RollbackPlan struct {
	Title    string    `json:"title"`
	From     string    `json:"from"`
	Confirm  string    `json:"confirm"`
	Versions []Version `json:"versions"`
	Note     string    `json:"note,omitempty"`
}

// Version is one to go back to. An empty ID leaves the version alone.
type Version struct {
	ID     string     `json:"id"`
	Name   string     `json:"name"`
	Title  string     `json:"title,omitempty"`
	At     *time.Time `json:"at,omitempty"`
	Images []string   `json:"images,omitempty"`
	Note   string     `json:"note,omitempty"`
	// Blocked says that it is listed but cannot be chosen; Note says why.
	Blocked bool       `json:"blocked,omitempty"`
	Chosen  bool       `json:"chosen,omitempty"`
	Warning string     `json:"warning,omitempty"`
	Merge   string     `json:"merge"`
	Data    []DataCopy `json:"data"`
	// DataNote says why no older data is offered.
	DataNote string `json:"dataNote,omitempty"`
}

// DataCopy is what the data of an app can be. An empty ID leaves it alone.
type DataCopy struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	At       *time.Time `json:"at,omitempty"`
	Version  string     `json:"version,omitempty"`
	Chosen   bool       `json:"chosen,omitempty"`
	Warnings []string   `json:"warnings"`
}

// RollbackRequest repeats what the person saw and chose, so that a plan that has
// changed since is refused instead of carried out.
type RollbackRequest struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Data    string `json:"data"`
	Confirm string `json:"confirm"`
}

// KeepData leaves the data of an app alone while its version goes back.
func KeepData(chosen bool) DataCopy {
	return DataCopy{Name: "Keep the data as it is now", Chosen: chosen, Warnings: []string{
		"Only the app's version and settings go back. Its data stays as it is now, and an older version may not be able to read data that a newer one changed.",
	}}
}

// OldData replaces the data of an app, alone or together with its version.
func OldData(id, name string, at time.Time, alone bool) DataCopy {
	settings := " Its version and settings go back too."
	if alone {
		settings = ""
	}
	return DataCopy{ID: id, Name: name, At: &at, Warnings: []string{
		"The app stops while its data is replaced with the older data." + settings + " Everything saved after that is lost. The data as it is now is backed up first.",
	}}
}
