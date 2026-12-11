package truenas

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

func mockTLS(t *testing.T,handler func(*websocket.Conn))ConnectionConfig{
	t.Helper()
	up:=websocket.Upgrader{}
	server:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		if r.URL.Path!="/api/current"{http.NotFound(w,r);return}
		conn,err:=up.Upgrade(w,r,nil);if err!=nil{return};defer conn.Close();handler(conn)
	}))
	t.Cleanup(server.Close)
	dir:=t.TempDir();key:=filepath.Join(dir,"key");ca:=filepath.Join(dir,"ca.pem")
	if err:=os.WriteFile(key,[]byte("test-secret"),0600);err!=nil{t.Fatal(err)}
	if err:=os.WriteFile(ca,pem.EncodeToMemory(&pem.Block{Type:"CERTIFICATE",Bytes:server.Certificate().Raw}),0600);err!=nil{t.Fatal(err)}
	return ConnectionConfig{URL:"wss"+strings.TrimPrefix(server.URL,"https")+"/api/current",Username:"test",APIKeyFile:key,CAFile:ca}
}

func reply(conn *websocket.Conn,id int,result any)error{return conn.WriteJSON(map[string]any{"jsonrpc":"2.0","id":id,"result":result})}
func login(conn *websocket.Conn)bool{
	var req rpcRequest
	if conn.ReadJSON(&req)!=nil||req.Method!="auth.login_ex"||req.ID!=1||req.Version!="2.0"||len(req.Params)!=1{return false}
	p,ok:=req.Params[0].(map[string]any)
	if !ok||p["api_key"]!="test-secret"||p["username"]!="test"||p["mechanism"]!="API_KEY_PLAIN"{return false}
	return reply(conn,1,map[string]any{"response_type":"SUCCESS"})==nil
}

func TestTLSAndAuthentication(t *testing.T){
	c:=mockTLS(t,func(conn *websocket.Conn){
		if !login(conn){return}
		var req rpcRequest;if conn.ReadJSON(&req)!=nil||req.Method!="system.version"{return}
		_ = conn.WriteJSON(map[string]any{"jsonrpc":"2.0","method":"notify","params":[]any{}})
		_ = reply(conn,req.ID,"TrueNAS-25.10.5")
	})
	client,err:=NewClient(c);if err!=nil{t.Fatal(err)}
	v,err:=client.Version(context.Background());if err!=nil||v!="TrueNAS-25.10.5"{t.Fatal(v,err)}
	bad:=c;bad.CAFile=""
	client,err=NewClient(bad);if err!=nil{t.Fatal(err)}
	if _,err:=client.Version(context.Background());err==nil{t.Fatal("untrusted TLS accepted")}
	bad=c;bad.URL=strings.Replace(bad.URL,"wss:","ws:",1)
	if _,err:=NewClient(bad);err==nil{t.Fatal("plaintext accepted")}
	if err:=os.Chmod(c.APIKeyFile,0644);err!=nil{t.Fatal(err)}
	if _,err:=NewClient(c);err==nil{t.Fatal("public API key accepted")}
}

func TestAuthRejectedAndErrorsRedacted(t *testing.T){
	c:=mockTLS(t,func(conn *websocket.Conn){
		var req rpcRequest;if conn.ReadJSON(&req)!=nil{return}
		_ = conn.WriteJSON(map[string]any{"jsonrpc":"2.0","id":1,"error":json.RawMessage(`{"code":-32001,"message":"test-secret"}`)})
	})
	client,err:=NewClient(c);if err!=nil{t.Fatal(err)}
	if _,err:=client.Version(context.Background());err==nil||strings.Contains(err.Error(),"test-secret"){t.Fatal(err)}
}
