package truenas

import(
	"context"
	"encoding/json"
	"testing"

	"github.com/gorilla/websocket"
)

func ptr[T any](v T)*T{return &v}
func goodDataset()Dataset{return Dataset{ID:"tank/photos",Type:"FILESYSTEM",Pool:"tank",Mountpoint:ptr("/mnt/tank/photos"),Locked:ptr(false),Encrypted:ptr(false)}}
func goodPool()Pool{return Pool{Name:"tank",GUID:"123",Status:"ONLINE",Healthy:ptr(true),Warning:ptr(false),Size:ptr(int64(100<<30)),Free:ptr(int64(20<<30)),Scan:json.RawMessage("null"),Expand:json.RawMessage("null")}}

func TestDiscoveryAndHealthRPC(t *testing.T){
	c:=mockTLS(t,func(conn *websocket.Conn){
		if !login(conn){return}
		var req rpcRequest;if conn.ReadJSON(&req)!=nil{return}
		switch req.Method{
		case "pool.dataset.query":
			if len(req.Params)!=2{return}
			_ = reply(conn,req.ID,[]Dataset{goodDataset()})
		case "pool.query":
			_ = reply(conn,req.ID,[]Pool{goodPool()})
		case "alert.list":
			_ = reply(conn,req.ID,[]StorageAlert{})
		}
	})
	client,err:=NewClient(c);if err!=nil{t.Fatal(err)}
	ds,err:=client.Datasets(context.Background());if err!=nil||len(ds)!=1{t.Fatal(ds,err)}
	if _,err:=Select(ds,Selection{Dataset:"tank/photos",Source:"/mnt/tank/photos",PoolGUID:"123"});err!=nil{t.Fatal(err)}
	h,err:=client.Health(context.Background(),"tank");if err!=nil||!h.Allowed{t.Fatal(h,err)}
}
func TestSelectionFailClosed(t *testing.T){
	for _,change:=range []func(*Dataset){
		func(d *Dataset){d.Type="VOLUME"},
		func(d *Dataset){d.Locked=ptr(true)},
		func(d *Dataset){d.Locked=nil},
		func(d *Dataset){d.Mountpoint=ptr("/other")},
		func(d *Dataset){d.Encrypted=ptr(true);d.KeyLoaded=ptr(false)},
		func(d *Dataset){d.ID="tank/ix-apps"},
		func(d *Dataset){d.ID="tank"},
	}{
		d:=goodDataset();change(&d);if d.Eligible(){t.Fatal("unsafe dataset eligible",d)}
	}
	for _,s:=range []Selection{{"tank/photos","/mnt/tank/photos/child","123"},{"tank/../photos","/mnt/tank/../photos","123"},{"tank/.system","/mnt/tank/.system","123"}}{
		if s.Validate()==nil{t.Fatal("accepted",s)}
	}
}
func TestHealthFailClosed(t *testing.T){
	if h:=Evaluate("tank",[]Pool{goodPool()});!h.Allowed{t.Fatal(h)}
	for _,change:=range []func(*Pool){
		func(p *Pool){p.Status="DEGRADED"},
		func(p *Pool){p.Warning=ptr(true)},
		func(p *Pool){p.Healthy=nil},
		func(p *Pool){p.Free=ptr(int64(5<<30))},
		func(p *Pool){p.Free=nil},
		func(p *Pool){p.Scan=json.RawMessage(`{"state":"SCANNING","function":"RESILVER"}`)},
		func(p *Pool){p.Expand=nil},
		func(p *Pool){p.Scan=json.RawMessage(`{"state":"UNRECOGNIZED"}`)},
	}{
		p:=goodPool();change(&p);if h:=Evaluate("tank",[]Pool{p});h.Allowed{t.Fatal("unsafe pool permitted",h)}
	}
	if h:=Evaluate("tank",nil);h.Allowed{t.Fatal(h)}
}

func TestActualTrueNASHealthShapes(t *testing.T){
	for _,tc:=range []struct{name,status string;healthy bool;scan string;reason string}{
		{"single","ONLINE",false,`{"function":"SCRUB","state":"FINISHED","errors":1}`,"pool_unhealthy"},
		{"raid","DEGRADED",false,`{"function":"SCRUB","state":"FINISHED","errors":0}`,"pool_unhealthy"},
		{"test","ONLINE",true,`{"function":"SCRUB","state":"FINISHED","errors":1}`,"pool_scan_errors_or_unknown"},
		{"test","ONLINE",true,`{"function":"SCRUB","state":"FINISHED"}`,"pool_scan_errors_or_unknown"},
		{"test","ONLINE",true,`{"function":"SCRUB","state":"FINISHED","errors":0}`,"ok"},
	}{
		t.Run(tc.name+tc.reason,func(t *testing.T){
			p:=goodPool();p.Name=tc.name;p.Status=tc.status;p.Healthy=ptr(tc.healthy);p.Scan=json.RawMessage(tc.scan)
			h:=Evaluate(p.Name,[]Pool{p})
			if h.Reason!=tc.reason||h.Allowed!=(tc.reason=="ok"){t.Fatal(h)}
		})
	}
}
