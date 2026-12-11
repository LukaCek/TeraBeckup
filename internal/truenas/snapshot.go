package truenas

import(
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
)

var ownedName=regexp.MustCompile("^terabeckup-[1-9][0-9]*-[a-f0-9]{24}$")

type Snapshot struct{
	ID string `json:"id"`
	Dataset string `json:"dataset"`
	Name string `json:"snapshot_name"`
	TXG string `json:"createtxg"`
}

func newSnapshotName(jobID int64)(string,error){
	if jobID<=0{return "",errors.New("invalid job ID")}
	b:=make([]byte,12)
	if _,err:=rand.Read(b);err!=nil{return "",err}
	return fmt.Sprintf("terabeckup-%d-%s",jobID,hex.EncodeToString(b)),nil
}

func validSnapshot(s Snapshot,dataset,name string)bool{
	return validDataset(dataset)&&ownedName.MatchString(name)&&s.ID==dataset+"@"+name&&s.Dataset==dataset&&s.Name==name&&s.TXG!=""
}

func(c *Client)createSnapshot(ctx context.Context,dataset,name string)(Snapshot,error){
	var out Snapshot
	if !validDataset(dataset)||!ownedName.MatchString(name){return out,errors.New("invalid snapshot request")}
	err:=c.call(ctx,"pool.snapshot.create",[]any{map[string]any{"dataset":dataset,"name":name,"recursive":false}},&out)
	if err!=nil{return Snapshot{},err}
	if !validSnapshot(out,dataset,name){return Snapshot{},errors.New("snapshot create result could not be verified")}
	return out,nil
}

func(c *Client)findSnapshot(ctx context.Context,dataset,name string)(Snapshot,bool,error){
	var out []Snapshot
	if !validDataset(dataset)||!ownedName.MatchString(name){return Snapshot{},false,errors.New("invalid snapshot identity")}
	id:=dataset+"@"+name
	err:=c.call(ctx,"pool.snapshot.query",[]any{[][]any{{"id","=",id}},map[string]any{}},&out)
	if err!=nil{return Snapshot{},false,err}
	if out==nil{return Snapshot{},false,errors.New("invalid snapshot query result")}
	if len(out)==0{return Snapshot{},false,nil}
	if len(out)!=1||!validSnapshot(out[0],dataset,name){return Snapshot{},false,errors.New("snapshot identity mismatch")}
	return out[0],true,nil
}

// Only invoked after a successful create and backup in this process. Verify the
// exact transaction group and identity before a non-recursive, non-deferred
// deletion. Never retry a mutation after an uncertain result.
func(c *Client)deleteCreated(ctx context.Context,created Snapshot)error{
	if !validSnapshot(created,created.Dataset,created.Name){return errors.New("invalid owned snapshot")}
	s,found,err:=c.findSnapshot(ctx,created.Dataset,created.Name)
	if err!=nil||!found||s.TXG!=created.TXG{return errors.New("snapshot ownership cannot be verified")}
	var ok bool
	err=c.call(ctx,"pool.snapshot.delete",[]any{created.ID,map[string]any{"recursive":false,"defer":false}},&ok)
	if err!=nil||!ok{return errors.New("snapshot deletion unconfirmed")}
	_,found,err=c.findSnapshot(ctx,created.Dataset,created.Name)
	if err!=nil||found{return errors.New("snapshot absence unconfirmed")}
	return nil
}
