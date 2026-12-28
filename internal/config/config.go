// Package config loads administrator-controlled local configuration.
package config

import (
	"bytes"
 "crypto/rand"
 "encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/LukaCek/TeraBeckup/internal/repository"
	"github.com/LukaCek/TeraBeckup/internal/truenas"
)

type Config struct{
	Version int `json:"version"`
	TokenFile string `json:"api_token_file"`
	Repositories []repository.Config `json:"repositories"`
	TrueNAS *truenas.Settings `json:"truenas,omitempty"`
}

func privateRead(path string,limit int64)([]byte,error){
	if !filepath.IsAbs(path)||filepath.Clean(path)!=path{return nil,errors.New("file path must be absolute and canonical")}
	real,err:=filepath.EvalSymlinks(path);if err!=nil{return nil,err}
	if real!=path{return nil,errors.New("symlink configuration/secret is not allowed")}
	f,err:=os.Open(path);if err!=nil{return nil,err};defer f.Close()
	info,err:=f.Stat();if err!=nil{return nil,err}
	if !info.Mode().IsRegular()||info.Mode().Perm()&0077!=0||info.Size()>limit{return nil,errors.New("configuration/secret must be a private regular file within size limit")}
	b,err:=io.ReadAll(io.LimitReader(f,limit+1));if err!=nil{return nil,err}
	if int64(len(b))>limit{return nil,errors.New("file too large")}
	return b,nil
}
func contains(root,path string)bool{
	rel,err:=filepath.Rel(root,path)
	return err==nil&&rel!=".."&&!strings.HasPrefix(rel,".."+string(filepath.Separator))
}
func overlap(a,b string)bool{return contains(a,b)||contains(b,a)}

func Load(path,stateDir string)(Config,string,error){
	var c Config
	abs,err:=filepath.Abs(path);if err!=nil{return c,"",err}
	state,err:=filepath.Abs(stateDir);if err!=nil{return c,"",err}
	b,err:=privateRead(abs,1024*1024);if err!=nil{return c,"",err}
	d:=json.NewDecoder(bytes.NewReader(b));d.DisallowUnknownFields()
	if err:=d.Decode(&c);err!=nil{return c,"",errors.New("invalid engine configuration")}
	if d.Decode(new(any))!=io.EOF||c.Version!=1||len(c.Repositories)==0||len(c.Repositories)>100{return c,"",errors.New("invalid engine configuration")}
	t,err:=privateRead(c.TokenFile,256);if err!=nil{return c,"",err}
	seen:=map[string]bool{}
	for _,r:=range c.Repositories{
		if seen[r.ID]{return c,"",errors.New("duplicate repository ID")};seen[r.ID]=true
		for _,root:=range append(append([]string(nil),r.SourceRoots...),r.RestoreRoot){
			if contains(root,abs)||contains(root,c.TokenFile)||overlap(root,state){return c,"",errors.New("source/restore overlaps private engine state or configuration")}
		}
		if filepath.IsAbs(r.Location)&&(overlap(r.Location,state)||contains(r.Location,abs)||contains(r.Location,c.TokenFile)){return c,"",errors.New("repository overlaps private engine state or configuration")}
	}
	if c.TrueNAS!=nil{
		if err:=c.TrueNAS.Validate(c.Repositories);err!=nil{return c,"",err}
        for _,r:=range c.Repositories{
            for _,source:=range c.TrueNAS.EmergencyFor(r.ID){
                root:=source.Source
                if contains(root,abs)||contains(root,c.TokenFile)||overlap(root,state)||contains(root,c.TrueNAS.Connection.APIKeyFile)||(c.TrueNAS.Connection.CAFile!=""&&contains(root,c.TrueNAS.Connection.CAFile)){return c,"",errors.New("emergency source overlaps private configuration or state")}
            }
        }

		for _,r:=range c.Repositories{
			for _,root:=range append(append([]string(nil),r.SourceRoots...),r.RestoreRoot){
				if contains(root,c.TrueNAS.Connection.APIKeyFile)||(c.TrueNAS.Connection.CAFile!=""&&contains(root,c.TrueNAS.Connection.CAFile)){return c,"",errors.New("TrueNAS credential or CA overlaps a data root")}
				for _,other:=range c.Repositories{
					if contains(root,other.PasswordFile)||(other.RcloneConfig!=""&&contains(root,other.RcloneConfig)){return c,"",errors.New("data root overlaps another repository secret")}
				}
			}
		}
	}
	return c,strings.TrimSpace(string(t)),nil
}

func LoadNASConnection(path string)(truenas.ConnectionConfig,error){
	var c truenas.ConnectionConfig
	abs,err:=filepath.Abs(path);if err!=nil{return c,err}
	b,err:=privateRead(abs,64*1024);if err!=nil{return c,err}
	d:=json.NewDecoder(bytes.NewReader(b));d.DisallowUnknownFields()
	if d.Decode(&c)!=nil||d.Decode(new(any))!=io.EOF{return c,errors.New("invalid TrueNAS connection config")}
	return c,nil
}

// SetupPlan is supplied by the installer, not by the browser. The operator
// approves exactly one source and an isolated restore root before setup starts.
type SetupPlan struct {
 Version int `json:"version"`
 TokenFile string `json:"api_token_file"`
 Source string `json:"source"`
 RestoreRoot string `json:"restore_root"`
 TrueNAS *truenas.Settings `json:"truenas,omitempty"`
}

func LoadSetupPlan(path string) (SetupPlan, string, error) {
 p,err:=readSetupPlan(path)
 if err!=nil{return p,"",err}
 token,err:=privateRead(p.TokenFile,256)
 return p,strings.TrimSpace(string(token)),err
}

func readSetupPlan(path string) (SetupPlan, error) {
 var p SetupPlan
 abs,err:=filepath.Abs(path);if err!=nil{return p,err}
 b,err:=privateRead(abs,64*1024);if err!=nil{return p,err}
 d:=json.NewDecoder(bytes.NewReader(b));d.DisallowUnknownFields()
 if d.Decode(&p)!=nil||d.Decode(new(any))!=io.EOF||p.Version!=1{return p,errors.New("invalid setup plan")}
 return p,nil
}

// LoadLocalSetupPlan stores an internal API token beneath the private state
// directory; the browser never needs to know this value.
func LoadLocalSetupPlan(path,state string)(SetupPlan,string,error){
 p,err:=readSetupPlan(path);if err!=nil{return p,"",err}
 dir,err:=filepath.Abs(state);if err!=nil{return p,"",err}
 if err=os.MkdirAll(dir,0700);err!=nil{return p,"",err}
 real,err:=filepath.EvalSymlinks(dir)
 info,e:=os.Lstat(dir)
 if err!=nil||real!=dir||e!=nil||!info.IsDir()||info.Mode().Perm()&0077!=0{return p,"",errors.New("invalid private state dir")}
 p.TokenFile=filepath.Join(dir,"internal-api.token")
 b,err:=privateRead(p.TokenFile,256)
 if err==nil{return p,strings.TrimSpace(string(b)),nil}
 if !errors.Is(err,os.ErrNotExist){return p,"",err}
 raw:=make([]byte,32);rand.Read(raw)
 tok:=base64.RawURLEncoding.EncodeToString(raw)
 f,err:=os.CreateTemp(dir,".internal-token-");if err!=nil{return p,"",err}
 defer os.Remove(f.Name())
 _,err=f.WriteString(tok+"\n")
 if err==nil{err=f.Sync()}
 if e:=f.Close();err==nil{err=e}
 if err!=nil{return p,"",err}
 if err=os.Link(f.Name(),p.TokenFile);err!=nil{return p,"",err}
 d,err:=os.Open(dir);if err!=nil{return p,"",err};defer d.Close()
 return p,tok,d.Sync()
}
