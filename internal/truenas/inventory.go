package truenas

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var guidPattern=regexp.MustCompile("^[0-9]{1,20}$")
var datasetPattern=regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.:-]*(/[A-Za-z0-9][A-Za-z0-9_.:-]*)+$")

type Dataset struct{
	ID string `json:"id"`
	Type string `json:"type"`
	Pool string `json:"pool"`
	Mountpoint *string `json:"mountpoint"`
	Locked *bool `json:"locked"`
	Encrypted *bool `json:"encrypted"`
	KeyLoaded *bool `json:"key_loaded"`
	Used json.RawMessage `json:"used,omitempty"`
}

func validDataset(id string)bool{
	if len(id)>255||!datasetPattern.MatchString(id){return false}
	for _,s:=range strings.Split(id,"/"){
		switch s{case ".", "..", ".system", "ix-apps", "ix-applications", "ix-virt":return false}
		if strings.HasPrefix(s,"."){return false}
	}
	return true
}

// Only ordinary explicitly selected filesystem datasets with conventional
// mountpoints are supported. Pool roots, zvols and internal datasets are not.
func(d Dataset)Eligible()bool{
	if !validDataset(d.ID)||d.Type!="FILESYSTEM"||d.Pool!=strings.SplitN(d.ID,"/",2)[0]||d.Mountpoint==nil||*d.Mountpoint!="/mnt/"+d.ID||d.Locked==nil||*d.Locked||d.Encrypted==nil{return false}
	return !*d.Encrypted||(d.KeyLoaded!=nil&&*d.KeyLoaded)
}

func(c *Client)Datasets(ctx context.Context)([]Dataset,error){
	var out []Dataset
	err:=c.call(ctx,"pool.dataset.query",[]any{[]any{},map[string]any{"extra":map[string]any{"flat":true,"retrieve_children":true,"retrieve_user_props":false}}},&out)
	if err!=nil{return nil,err}
	if out==nil{return nil,errors.New("invalid dataset inventory")}
	seen:=map[string]bool{}
	for _,d:=range out{if d.ID==""||seen[d.ID]{return nil,errors.New("invalid or duplicate dataset")};seen[d.ID]=true}
	sort.Slice(out,func(i,j int)bool{return out[i].ID<out[j].ID})
	return out,nil
}

type Selection struct{
	Dataset string `json:"dataset"`
	Source string `json:"source"`
	PoolGUID string `json:"pool_guid"`
}

func(s Selection)Validate()error{
	if !guidPattern.MatchString(s.PoolGUID)||s.PoolGUID=="0"||!validDataset(s.Dataset)||s.Source!="/mnt/"+s.Dataset||filepath.Clean(s.Source)!=s.Source{return errors.New("invalid dataset selection: use exact /mnt/dataset path")}
	return nil
}

func Select(list []Dataset,s Selection)(Dataset,error){
	if err:=s.Validate();err!=nil{return Dataset{},err}
	for _,d:=range list{if d.ID==s.Dataset&&d.Eligible()&&*d.Mountpoint==s.Source{return d,nil}}
	return Dataset{},errors.New("selected dataset unavailable, locked or unsupported")
}
