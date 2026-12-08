package truenas

import(
	"context"
	"errors"
	"encoding/json"
)

type Pool struct{
	Name string `json:"name"`
	GUID string `json:"guid"`
	Status string `json:"status"`
	Healthy *bool `json:"healthy"`
	Warning *bool `json:"warning"`
	Size *int64 `json:"size"`
	Free *int64 `json:"free"`
	Scan json.RawMessage `json:"scan"`
	Expand json.RawMessage `json:"expand"`
}

func(c *Client)Pools(ctx context.Context)([]Pool,error){
	var out []Pool
	err:=c.call(ctx,"pool.query",[]any{[]any{},map[string]any{}},&out)
	if err!=nil{return nil,err}
	if out==nil{return nil,errors.New("invalid pool inventory")}
	return out,nil
}

type Health struct{
	Pool string `json:"pool"`
	GUID string `json:"guid,omitempty"`
	Allowed bool `json:"allowed"`
	Reason string `json:"reason"`
}

func idle(raw json.RawMessage)bool{
	if string(raw)=="null"{return true}
	if len(raw)==0{return false}
	var v struct{State *string `json:"state"`}
	if json.Unmarshal(raw,&v)!=nil{return false}
	if v.State==nil{
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw,&fields)!=nil||string(fields["state"])!="null"{return false}
		for _,value:=range fields{if string(value)!="null"{return false}}
		return true
	}
	switch *v.State{case "NONE","FINISHED","CANCELED":return true;default:return false}
}

// A finished scan with errors is not a clean pool even if ONLINE.
// Missing error counts on finished scans are treated as unknown.
func scanClean(raw json.RawMessage)bool{
	if string(raw)=="null"{return true}
	var v struct{State *string `json:"state"`; Errors *int64 `json:"errors"`}
	if json.Unmarshal(raw,&v)!=nil{return false}
	if v.Errors!=nil&&*v.Errors!=0{return false}
	if v.State!=nil&&*v.State=="FINISHED"{return v.Errors!=nil}
	return true
}

// Fail closed if status/capacity is missing, a scrub/resilver or expansion is
// active, or pool has a warning. Reserve at least 10% and 1 GiB free.
func Evaluate(pool string,list []Pool)Health{
	h:=Health{Pool:pool,Reason:"pool_unknown"}
	var found *Pool
	for i:=range list{if list[i].Name==pool{if found!=nil{return h};found=&list[i]}}
	if found==nil{return h}
	p:=found
	h.GUID=p.GUID
	if p.GUID==""{return h}
	if p.Status!="ONLINE"||p.Healthy==nil||!*p.Healthy||p.Warning==nil||*p.Warning{h.Reason="pool_unhealthy";return h}
	if !idle(p.Scan)||!idle(p.Expand){h.Reason="pool_busy_or_unknown";return h}
	if !scanClean(p.Scan){h.Reason="pool_scan_errors_or_unknown";return h}
	if p.Size==nil||p.Free==nil||*p.Size<=0||*p.Free<0||*p.Free>*p.Size{h.Reason="capacity_unknown";return h}
	if *p.Free<1<<30||*p.Free<(*p.Size/10){h.Reason="pool_low_space";return h}
	h.Allowed=true;h.Reason="ok";return h
}

func(c *Client)Health(ctx context.Context,pool string)(Health,error){
	list,err:=c.Pools(ctx)
	if err!=nil{return Health{Pool:pool,Reason:"api_unavailable"},err}
	h:=Evaluate(pool,list)
	if !h.Allowed{return h,nil}
	alerts,err:=c.StorageAlerts(ctx)
	if err!=nil{h.Allowed=false;h.Reason="storage_alerts_unavailable";return h,err}
	return ApplyStorageAlerts(h,alerts),nil
}
