// Package truenas implements a narrow TrueNAS 25.10 JSON-RPC client.
package truenas

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

type ConnectionConfig struct {
	URL string `json:"url"`
	Username string `json:"username"`
	APIKeyFile string `json:"api_key_file"`
	CAFile string `json:"ca_file,omitempty"`
}

type Client struct {
	endpoint string
	username string
	keyFile string
	dialer websocket.Dialer
}

func readPrivate(path string) (string,error) {
	if !filepath.IsAbs(path)||filepath.Clean(path)!=path{return "",errors.New("invalid secret path")}
	real,err:=filepath.EvalSymlinks(path);if err!=nil||real!=path{return "",errors.New("invalid secret path")}
	f,err:=os.Open(path);if err!=nil{return "",errors.New("cannot open TrueNAS secret")}
	defer f.Close()
	info,err:=f.Stat();if err!=nil||!info.Mode().IsRegular()||info.Mode().Perm()&0077!=0||info.Size()>4096{return "",errors.New("TrueNAS secret must be a private regular file")}
	b,err:=io.ReadAll(io.LimitReader(f,4097));if err!=nil||len(b)>4096{return "",errors.New("invalid TrueNAS secret")}
	key:=strings.TrimSpace(string(b));if key==""||strings.ContainsAny(key,"\r\n\x00"){return "",errors.New("invalid TrueNAS secret")}
	return key,nil
}

func NewClient(c ConnectionConfig)(*Client,error){
	u,err:=url.Parse(c.URL)
	if err!=nil||u.Scheme!="wss"||u.Hostname()==""||u.User!=nil||u.RawQuery!=""||u.Fragment!=""||u.Path!="/api/current"||u.RawPath!=""{
		return nil,errors.New("TrueNAS endpoint must be wss://host/api/current")
	}
	if strings.TrimSpace(c.Username)==""||len(c.Username)>256{return nil,errors.New("invalid TrueNAS username")}
	if _,err:=readPrivate(c.APIKeyFile);err!=nil{return nil,err}
	tlsConfig:=&tls.Config{MinVersion:tls.VersionTLS12}
	if c.CAFile!=""{
		if !filepath.IsAbs(c.CAFile)||filepath.Clean(c.CAFile)!=c.CAFile{return nil,errors.New("invalid CA path")}
		f,err:=os.Open(c.CAFile);if err!=nil{return nil,errors.New("cannot open CA file")}
		b,err:=io.ReadAll(io.LimitReader(f,1024*1024+1));f.Close()
		if err!=nil||len(b)>1024*1024{return nil,errors.New("invalid CA file")}
		pool:=x509.NewCertPool()
		if !pool.AppendCertsFromPEM(b){return nil,errors.New("invalid CA certificate")}
		tlsConfig.RootCAs=pool
	}
	return &Client{endpoint:u.String(),username:c.Username,keyFile:c.APIKeyFile,dialer:websocket.Dialer{HandshakeTimeout:5*time.Second,TLSClientConfig:tlsConfig}},nil
}

type rpcRequest struct{
	Version string `json:"jsonrpc"`
	ID int `json:"id"`
	Method string `json:"method"`
	Params []any `json:"params"`
}
type rpcResponse struct{
	Version string `json:"jsonrpc"`
	ID *int `json:"id"`
	Method string `json:"method"`
	Result json.RawMessage `json:"result"`
	Error json.RawMessage `json:"error"`
}

// Only fixed typed methods call rpc. The raw remote message is never returned
// or logged; it can contain credentials. Mutating calls are never retried.
func rpc(conn *websocket.Conn,id int,method string,params []any,out any)error{
	if params==nil{params=[]any{}}
	if err:=conn.WriteJSON(rpcRequest{"2.0",id,method,params});err!=nil{return errors.New("TrueNAS request write failed")}
	for i:=0;i<32;i++{
		var r rpcResponse
		if err:=conn.ReadJSON(&r);err!=nil{return errors.New("TrueNAS response read failed")}
		if r.Version!="2.0"{return errors.New("invalid TrueNAS RPC protocol")}
		if r.ID==nil&&r.Method!=""{continue}
		if r.ID==nil||*r.ID!=id{return errors.New("unexpected TrueNAS RPC response")}
		if len(r.Error)>0&&string(r.Error)!="null"{return fmt.Errorf("TrueNAS method %s rejected request",method)}
		if len(r.Result)==0||string(r.Result)=="null"{return errors.New("missing TrueNAS result")}
		if err:=json.Unmarshal(r.Result,out);err!=nil{return errors.New("invalid TrueNAS response shape")}
		return nil
	}
	return errors.New("too many TrueNAS notifications")
}

// Use a fresh, bounded TLS connection per operation. This avoids shared session
// races and reconnect ambiguity. Closing on cancellation also bounds blocked IO.
func(c *Client)call(ctx context.Context,method string,params []any,out any)error{
	ctx,cancel:=context.WithTimeout(ctx,15*time.Second);defer cancel()
	key,err:=readPrivate(c.keyFile);if err!=nil{return err}
	conn,resp,err:=c.dialer.DialContext(ctx,c.endpoint,nil)
	if err!=nil{if resp!=nil&&resp.Body!=nil{resp.Body.Close()};return errors.New("TrueNAS TLS connection failed")}
	defer conn.Close()
	stop:=context.AfterFunc(ctx,func(){conn.Close()});defer stop()
	conn.SetReadLimit(8*1024*1024)
	deadline,_:=ctx.Deadline();conn.SetReadDeadline(deadline);conn.SetWriteDeadline(deadline)
	var auth struct{ResponseType string `json:"response_type"`}
	if err:=rpc(conn,1,"auth.login_ex",[]any{map[string]any{"mechanism":"API_KEY_PLAIN","username":c.username,"api_key":key,"login_options":map[string]any{"user_info":false}}},&auth);err!=nil{return errors.New("TrueNAS authentication failed")}
	if auth.ResponseType!="SUCCESS"{return errors.New("TrueNAS authentication rejected")}
	return rpc(conn,2,method,params,out)
}

func(c *Client)Version(ctx context.Context)(string,error){
	var v string
	err:=c.call(ctx,"system.version",nil,&v)
	return v,err
}
