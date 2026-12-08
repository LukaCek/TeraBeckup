package truenas

import(
	"context"
	"testing"
	"github.com/gorilla/websocket"
)

func TestStorageAlertPolicy(t *testing.T){
	h:=Evaluate("tank",[]Pool{goodPool()})
	for _,a:=range []StorageAlert{
		{Class:"SMART",Level:"CRITICAL",Dismissed:ptr(false)},
		{Class:"VolumeStatus",Source:"VolumeStatus",Level:"CRITICAL",Dismissed:ptr(false)},
		{Class:"VolumeStatus",Source:"",Level:"CRITICAL",Dismissed:ptr(true)},
		{Class:"DiskTemperature",Level:"WARNING",Dismissed:ptr(true)},
		{Class:"PoolStatus",Level:"UNKNOWN",Dismissed:ptr(false)},
	}{if ApplyStorageAlerts(h,[]StorageAlert{a}).Allowed{t.Fatal("unsafe alert accepted",a)}}
	if !ApplyStorageAlerts(h,[]StorageAlert{{Class:"SMART",Level:"INFO",Dismissed:ptr(false)},{Class:"CertificateExpired",Level:"WARNING",Dismissed:ptr(false)}}).Allowed{t.Fatal("non-storage/informational alert blocked")}
}
func TestHealthAlertRPC(t *testing.T){
	c:=mockTLS(t,func(conn *websocket.Conn){
		if !login(conn){return}
		var req rpcRequest;if conn.ReadJSON(&req)!=nil{return}
		switch req.Method{
		case "pool.query":_ = reply(conn,req.ID,[]Pool{goodPool()})
		case "alert.list":_ = reply(conn,req.ID,[]StorageAlert{{Class:"VolumeStatus",Source:"VolumeStatus",Level:"CRITICAL",Dismissed:ptr(true)}})
		}
	})
	client,err:=NewClient(c);if err!=nil{t.Fatal(err)}
	h,err:=client.Health(context.Background(),"tank")
	if err!=nil||h.Allowed||h.Reason!="storage_alert"{t.Fatal(h,err)}
}
