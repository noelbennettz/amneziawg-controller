package server

// Every contract operation has one declared surface in this panel: a form, a
// named read, or explicitly not offered. The map is the single list a new route
// is checked against, so a form or read cannot quietly reach an operation the
// panel has not decided to expose, and the audit test cannot drift from the
// handlers.
const (
	surfaceForm       = "form"
	surfaceRead       = "read"
	surfaceNotOffered = "not-offered"
)

type operationSurface struct {
	Kind   string
	Reason string
}

var operationSurfaces = map[string]operationSurface{
	"instance.info": {surfaceNotOffered, "a beat already carries the instance document, and GET /api/instance is refused unless the box's own pull switch is on"},
	"server.list":   {surfaceNotOffered, "the beat inventory carries the server list"},

	"server.create":          {surfaceForm, ""},
	"server.import":          {surfaceForm, ""},
	"server.update":          {surfaceForm, ""},
	"server.delete":          {surfaceForm, ""},
	"server.start":           {surfaceForm, ""},
	"server.stop":            {surfaceForm, ""},
	"server.info":            {surfaceRead, ""},
	"server.config":          {surfaceRead, ""},
	"server.config.download": {surfaceNotOffered, "the server-config answer already downloads from its read card"},

	"clients.all":         {surfaceNotOffered, "the beat inventory carries every client"},
	"client.list":         {surfaceRead, ""},
	"client.add":          {surfaceForm, ""},
	"client.update":       {surfaceForm, ""},
	"client.delete":       {surfaceForm, ""},
	"client.allowedips":   {surfaceNotOffered, "the client editor's single PUT carries allowed_ips"},
	"client.isettings":    {surfaceNotOffered, "the client editor's single PUT carries apply_i_settings and i_settings"},
	"client.config":       {surfaceRead, ""},
	"client.configboth":   {surfaceRead, ""},
	"client.link":         {surfaceRead, ""},
	"client.suspend":      {surfaceForm, ""},
	"client.activate":     {surfaceForm, ""},
	"client.resettraffic": {surfaceNotOffered, "the client editor's single PUT takes the counter reset"},
	"client.suspendtime":  {surfaceNotOffered, "the client editor's single PUT carries suspend_at"},

	"traffic":            {surfaceRead, ""},
	"system.status":      {surfaceRead, ""},
	"system.diagnostics": {surfaceRead, ""},
}
