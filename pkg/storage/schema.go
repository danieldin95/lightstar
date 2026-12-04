package storage

import (
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
)

func NewDataStore(pol Pool) schema.DataStore {
	obj := schema.DataStore{}
	xml, _ := pol.GetXMLDesc(0)
	xmlObj := &PoolXML{}
	_ = libstar.XML.Decode(xmlObj, xml)

	obj.Id = xmlObj.Name
	obj.Name = xmlObj.Name
	obj.UUID = xmlObj.UUID
	if len(obj.Name) == 2 && libstar.IsDigit(obj.Name) {
		obj.Name = "datastore@" + obj.Name
	}
	obj.Type = xmlObj.Type
	if pol.directory {
		// Directory datastores already keep their autostart flag in
		// datastores.json, which is LightStar-owned state.
		obj.Auto, _ = pol.IsAutostart()
	} else {
		obj.Auto = schema.AUTOSTART.Has(schema.AutostartDatastore, pol.Name)
	}
	switch obj.Type {
	case "netfs":
		if xmlObj.Source.Format.Type == "nfs" {
			obj.Source = "nfs://" + xmlObj.Source.Host.Name + xmlObj.Source.Dir.Path
		}
		if xmlObj.Source.Format.Type == "auto" {
			obj.Source = "auto://" + xmlObj.Source.Host.Name + xmlObj.Source.Dir.Path
		}
	case "dir":
		obj.Source = obj.Type + "://" + xmlObj.Target.Path
	default:
		obj.Source = obj.Type + "://" + obj.Name
	}
	if info, err := pol.GetInfo(); err == nil {
		obj.State = PoolState2Str(info.State)
		obj.Capacity = info.Capacity
		obj.Available = info.Available
		obj.Allocation = info.Allocation
	}
	return obj
}
