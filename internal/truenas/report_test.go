package truenas

import(
	"context"
	"testing"
	"github.com/gorilla/websocket"
)

func TestReadOnlyReport(t *testing.T){
	c:=mockTLS(t,func(conn *websocket.Conn){
		if !login(conn){return}
		var req rpcRequest;if conn.ReadJSON(&req)!=nil{return}
		switch req.Method{
		case "system.version":_ = reply(conn,req.ID,"TrueNAS-25.10.5")
		case "pool.dataset.query":_ = reply(conn,req.ID,[]Dataset{goodDataset()})
		case "pool.query":_ = reply(conn,req.ID,[]Pool{goodPool()})
		case "alert.list":_ = reply(conn,req.ID,[]StorageAlert{})
		}
	})
	client,err:=NewClient(c);if err!=nil{t.Fatal(err)}
	report,err:=NewInventory(client,map[string]Selection{"test":{"tank/photos","/mnt/tank/photos","123"}},nil).Inspect(context.Background())
	if err!=nil||!report.Supported||len(report.Datasets)!=1||!report.Datasets[0].Eligible||report.Datasets[0].SelectedRepository!="test"||len(report.Pools)!=1||!report.Pools[0].Health.Allowed{t.Fatal(report,err)}
	if SupportedVersion("TrueNAS-24.10.0")||SupportedVersion("TrueNAS-27.0.0"){t.Fatal("unverified version accepted")}
}
