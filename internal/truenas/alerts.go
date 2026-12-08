package truenas

import(
	"context"
	"errors"
	"strings"
)

// No raw alert text, args or mail data is exposed or logged. Classification
// is deliberately broad and conservative; it is not an independent SMART test.
type StorageAlert struct{
	Class string `json:"klass"`
	Source string `json:"source"`
	Level string `json:"level"`
	Dismissed *bool `json:"dismissed"`
}
func storageRelated(a StorageAlert)bool{
	key:=strings.ToLower(a.Class+" "+a.Source)
	for _,s:=range []string{"disk","smart","zfs","pool","volumestatus","resilver","scrub","nvme","storage"}{if strings.Contains(key,s){return true}}
	return false
}
func(c *Client)StorageAlerts(ctx context.Context)([]StorageAlert,error){
	var all []StorageAlert
	if err:=c.call(ctx,"alert.list",nil,&all);err!=nil{return nil,err}
	if all==nil{return nil,errors.New("invalid TrueNAS alert list")}
	out:=[]StorageAlert{}
	for _,a:=range all{
		if a.Class==""||a.Level==""||a.Dismissed==nil{return nil,errors.New("incomplete TrueNAS alert record")}
		if storageRelated(a){out=append(out,a)}
	}
	return out,nil
}

// Block all configured pools on a serious storage alert until an operator
// resolves it. Dismissing an alert is not proof of repair.
func ApplyStorageAlerts(h Health,alerts []StorageAlert)Health{
	if !h.Allowed{return h}
	for _,a:=range alerts{
		if !storageRelated(a){continue}
		switch strings.ToUpper(a.Level){case "INFO","NOTICE","DEBUG":continue}
		h.Allowed=false;h.Reason="storage_alert";return h
	}
	return h
}
