package upnpcd

import (
	"bytes"
	"encoding/xml"
	"net/http"
)

// service describes one UPnP service: its actions and state variables, from which
// the SCPD document is generated (UPnP Device Architecture 1.1, section 2.5).
type service struct {
	name    string // short name used in paths, e.g. "cds"
	typ     string // service type URN
	id      string // service ID URN
	actions []action
	vars    []stateVar
}

type action struct {
	name string
	in   []arg
	out  []arg
}

// arg is an action argument and the state variable it relates to.
type arg struct {
	name, related string
}

type stateVar struct {
	name    string
	typ     string // UPnP data type: string, ui4, i4, ...
	evented bool
	allowed []string
}

func (s *service) scpdPath() string    { return basePath + "/" + s.name + ".xml" }
func (s *service) controlPath() string { return basePath + "/ctl/" + s.name }
func (s *service) eventPath() string   { return basePath + "/evt/" + s.name }

func (s *service) action(name string) *action {
	for i := range s.actions {
		if s.actions[i].name == name {
			return &s.actions[i]
		}
	}
	return nil
}

const (
	cdsType = "urn:schemas-upnp-org:service:ContentDirectory:1"
	cmType  = "urn:schemas-upnp-org:service:ConnectionManager:1"
)

// ContentDirectory:1, section 2.
var cds = &service{
	name: "cds", typ: cdsType, id: "urn:upnp-org:serviceId:ContentDirectory",
	actions: []action{
		{name: "GetSearchCapabilities", out: []arg{{"SearchCaps", "SearchCapabilities"}}},
		{name: "GetSortCapabilities", out: []arg{{"SortCaps", "SortCapabilities"}}},
		{name: "GetSystemUpdateID", out: []arg{{"Id", "SystemUpdateID"}}},
		{
			name: "Browse",
			in: []arg{
				{"ObjectID", "A_ARG_TYPE_ObjectID"},
				{"BrowseFlag", "A_ARG_TYPE_BrowseFlag"},
				{"Filter", "A_ARG_TYPE_Filter"},
				{"StartingIndex", "A_ARG_TYPE_Index"},
				{"RequestedCount", "A_ARG_TYPE_Count"},
				{"SortCriteria", "A_ARG_TYPE_SortCriteria"},
			},
			out: []arg{
				{"Result", "A_ARG_TYPE_Result"},
				{"NumberReturned", "A_ARG_TYPE_Count"},
				{"TotalMatches", "A_ARG_TYPE_Count"},
				{"UpdateID", "A_ARG_TYPE_UpdateID"},
			},
		},
		{
			name: "Search",
			in: []arg{
				{"ContainerID", "A_ARG_TYPE_ObjectID"},
				{"SearchCriteria", "A_ARG_TYPE_SearchCriteria"},
				{"Filter", "A_ARG_TYPE_Filter"},
				{"StartingIndex", "A_ARG_TYPE_Index"},
				{"RequestedCount", "A_ARG_TYPE_Count"},
				{"SortCriteria", "A_ARG_TYPE_SortCriteria"},
			},
			out: []arg{
				{"Result", "A_ARG_TYPE_Result"},
				{"NumberReturned", "A_ARG_TYPE_Count"},
				{"TotalMatches", "A_ARG_TYPE_Count"},
				{"UpdateID", "A_ARG_TYPE_UpdateID"},
			},
		},
	},
	vars: []stateVar{
		{name: "SearchCapabilities", typ: "string"},
		{name: "SortCapabilities", typ: "string"},
		{name: "SystemUpdateID", typ: "ui4", evented: true},
		{name: "ContainerUpdateIDs", typ: "string", evented: true},
		{name: "A_ARG_TYPE_ObjectID", typ: "string"},
		{name: "A_ARG_TYPE_Result", typ: "string"},
		{name: "A_ARG_TYPE_SearchCriteria", typ: "string"},
		{name: "A_ARG_TYPE_BrowseFlag", typ: "string", allowed: []string{"BrowseMetadata", "BrowseDirectChildren"}},
		{name: "A_ARG_TYPE_Filter", typ: "string"},
		{name: "A_ARG_TYPE_SortCriteria", typ: "string"},
		{name: "A_ARG_TYPE_Index", typ: "ui4"},
		{name: "A_ARG_TYPE_Count", typ: "ui4"},
		{name: "A_ARG_TYPE_UpdateID", typ: "ui4"},
	},
}

// ConnectionManager:1, section 2.
var cm = &service{
	name: "cm", typ: cmType, id: "urn:upnp-org:serviceId:ConnectionManager",
	actions: []action{
		{name: "GetProtocolInfo", out: []arg{{"Source", "SourceProtocolInfo"}, {"Sink", "SinkProtocolInfo"}}},
		{name: "GetCurrentConnectionIDs", out: []arg{{"ConnectionIDs", "CurrentConnectionIDs"}}},
		{
			name: "GetCurrentConnectionInfo",
			in:   []arg{{"ConnectionID", "A_ARG_TYPE_ConnectionID"}},
			out: []arg{
				{"RcsID", "A_ARG_TYPE_RcsID"},
				{"AVTransportID", "A_ARG_TYPE_AVTransportID"},
				{"ProtocolInfo", "A_ARG_TYPE_ProtocolInfo"},
				{"PeerConnectionManager", "A_ARG_TYPE_ConnectionManager"},
				{"PeerConnectionID", "A_ARG_TYPE_ConnectionID"},
				{"Direction", "A_ARG_TYPE_Direction"},
				{"Status", "A_ARG_TYPE_ConnectionStatus"},
			},
		},
	},
	vars: []stateVar{
		{name: "SourceProtocolInfo", typ: "string", evented: true},
		{name: "SinkProtocolInfo", typ: "string", evented: true},
		{name: "CurrentConnectionIDs", typ: "string", evented: true},
		{
			name: "A_ARG_TYPE_ConnectionStatus", typ: "string",
			allowed: []string{"OK", "ContentFormatMismatch", "InsufficientBandwidth", "UnreliableChannel", "Unknown"},
		},
		{name: "A_ARG_TYPE_ConnectionManager", typ: "string"},
		{name: "A_ARG_TYPE_Direction", typ: "string", allowed: []string{"Input", "Output"}},
		{name: "A_ARG_TYPE_ProtocolInfo", typ: "string"},
		{name: "A_ARG_TYPE_ConnectionID", typ: "i4"},
		{name: "A_ARG_TYPE_AVTransportID", typ: "i4"},
		{name: "A_ARG_TYPE_RcsID", typ: "i4"},
	},
}

var services = []*service{cds, cm}

// scpd renders the service description document.
func (s *service) scpd() []byte {
	type xArg struct {
		Name      string `xml:"name"`
		Direction string `xml:"direction"`
		Related   string `xml:"relatedStateVariable"`
	}
	type xAction struct {
		Name string `xml:"name"`
		Args []xArg `xml:"argumentList>argument,omitempty"`
	}
	type xVar struct {
		SendEvents string   `xml:"sendEvents,attr"`
		Name       string   `xml:"name"`
		DataType   string   `xml:"dataType"`
		Allowed    []string `xml:"allowedValueList>allowedValue,omitempty"`
	}
	type xSCPD struct {
		XMLName    xml.Name  `xml:"urn:schemas-upnp-org:service-1-0 scpd"`
		Major      int       `xml:"specVersion>major"`
		Minor      int       `xml:"specVersion>minor"`
		Actions    []xAction `xml:"actionList>action"`
		StateTable []xVar    `xml:"serviceStateTable>stateVariable"`
	}
	doc := xSCPD{Major: 1, Minor: 0}
	for _, a := range s.actions {
		xa := xAction{Name: a.name}
		for _, in := range a.in {
			xa.Args = append(xa.Args, xArg{in.name, "in", in.related})
		}
		for _, out := range a.out {
			xa.Args = append(xa.Args, xArg{out.name, "out", out.related})
		}
		doc.Actions = append(doc.Actions, xa)
	}
	for _, v := range s.vars {
		ev := "no"
		if v.evented {
			ev = "yes"
		}
		doc.StateTable = append(doc.StateTable, xVar{SendEvents: ev, Name: v.name, DataType: v.typ, Allowed: v.allowed})
	}
	var b bytes.Buffer
	b.WriteString(xml.Header)
	enc := xml.NewEncoder(&b)
	enc.Indent("", "  ")
	_ = enc.Encode(doc)
	b.WriteByte('\n')
	return b.Bytes()
}

func serveSCPD(w http.ResponseWriter, s *service) {
	w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
	_, _ = w.Write(s.scpd())
}
