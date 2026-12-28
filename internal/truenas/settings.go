package truenas

import(
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"sort"
	"strings"

	"github.com/LukaCek/TeraBeckup/internal/repository"
	"github.com/LukaCek/TeraBeckup/internal/store"
)

type Settings struct{
	EnableSnapshots bool `json:"enable_snapshots"`
	Connection ConnectionConfig `json:"connection"`
	Selections map[string]Selection `json:"selections"`
	EmergencyMode bool `json:"emergency_mode,omitempty"`
	EmergencySelections map[string][]Selection `json:"emergency_selections,omitempty"`
}

// In TrueNAS mode all repositories must have an explicit, exact dataset
// selection; there is no fallback to backing up arbitrary live directories.
func(s Settings)Validate(repos []repository.Config)error{
	if !s.EnableSnapshots||len(repos)==0||len(s.Selections)!=len(repos){return errors.New("TrueNAS snapshot mode requires explicit opt-in and one selection per repository")}
	seen:=map[string]bool{}
	for _,r:=range repos{
		v,ok:=s.Selections[r.ID]
		if !ok||v.Validate()!=nil||seen[v.Dataset]||len(r.SourceRoots)!=1||r.SourceRoots[0]!=v.Source{return errors.New("invalid, duplicate or unmatched TrueNAS dataset selection")}
		seen[v.Dataset]=true
		for _,other:=range repos{
			if overlap(v.Source,other.RestoreRoot)||(filepath.IsAbs(other.Location)&&overlap(v.Source,other.Location)){return errors.New("TrueNAS source overlaps restore or local repository")}
		}
	}
    if len(s.EmergencySelections)>0&&!s.EmergencyMode{return errors.New("emergency sources require explicit emergency mode")}
    rescueSeen:=map[string]bool{}
    for repo,list:=range s.EmergencySelections{
        if _,ok:=s.Selections[repo];!ok||len(list)==0||len(list)>32{return errors.New("invalid emergency repository selection")}
        for _,v:=range list{
            if v.Validate()!=nil||rescueSeen[v.Dataset]{return errors.New("invalid or duplicate emergency dataset")}
            rescueSeen[v.Dataset]=true
            for _,other:=range repos{
                if overlap(v.Source,other.RestoreRoot)||(filepath.IsAbs(other.Location)&&overlap(v.Source,other.Location))||
                    containsPath(v.Source,other.PasswordFile)||(other.RcloneConfig!=""&&containsPath(v.Source,other.RcloneConfig)){return errors.New("emergency source overlaps private or writable paths")}
            }
        }
    }
    return nil
}
func containsPath(root,path string)bool{
	rel,err:=filepath.Rel(root,path)
	return err==nil&&rel!=".."&&!strings.HasPrefix(rel,".."+string(filepath.Separator))
}
func overlap(a,b string)bool{return containsPath(a,b)||containsPath(b,a)}

func(s Settings)Bind(b store.Binding)store.Binding{
	raw,_:=json.Marshal([]any{b.Fingerprint,s.Connection,s.Selections[b.ID]})
	hash:=sha256.Sum256(raw);b.Fingerprint=hex.EncodeToString(hash[:]);return b
}

func SupportedVersion(v string)bool{
	return strings.HasPrefix(v,"TrueNAS-25.10.")||strings.HasPrefix(v,"25.10.")
}

type DatasetInfo struct{
	Dataset
	Eligible bool `json:"eligible"`
	SelectedRepository string `json:"selected_repository,omitempty"`
}
type PoolInfo struct{
	Name string `json:"name"`
	GUID string `json:"guid"`
	Status string `json:"status"`
	Size *int64 `json:"size"`
	Free *int64 `json:"free"`
	Health Health `json:"health"`
}
type Report struct{
	Version string `json:"version"`
	Supported bool `json:"supported"`
	Datasets []DatasetInfo `json:"datasets"`
	Pools []PoolInfo `json:"pools"`
	Alerts []StorageAlert `json:"storage_alerts"`
}
type Inventory struct{
	client *Client
	selections map[string]Selection
	journal *Journal
	emergency map[string][]Selection
	emergencyVerify func(string,string)error
}
func NewInventory(c *Client,selections map[string]Selection,journal *Journal)*Inventory{
	copyOf:=map[string]Selection{};for k,v:=range selections{copyOf[k]=v}
	return &Inventory{client:c,selections:copyOf,journal:journal}
}
func(i *Inventory)Inspect(ctx context.Context)(Report,error){
	report:=Report{Datasets:[]DatasetInfo{},Pools:[]PoolInfo{}}
	v,err:=i.client.Version(ctx);if err!=nil{return report,err};report.Version=v;report.Supported=SupportedVersion(v)
	ds,err:=i.client.Datasets(ctx);if err!=nil{return report,err}
	pools,err:=i.client.Pools(ctx);if err!=nil{return report,err}
	alerts,err:=i.client.StorageAlerts(ctx);if err!=nil{return report,err};report.Alerts=alerts
	for _,d:=range ds{
		info:=DatasetInfo{Dataset:d,Eligible:d.Eligible()}
		for repo,s:=range i.selections{if s.Dataset==d.ID{info.SelectedRepository=repo;break}}
		report.Datasets=append(report.Datasets,info)
	}
	for _,p:=range pools{report.Pools=append(report.Pools,PoolInfo{Name:p.Name,GUID:p.GUID,Status:p.Status,Size:p.Size,Free:p.Free,Health:ApplyStorageAlerts(Evaluate(p.Name,pools),alerts)})}
	sort.Slice(report.Pools,func(a,b int)bool{return report.Pools[a].Name<report.Pools[b].Name})
	return report,nil
}
func(i *Inventory)Pending()([]Intent,error){
	if i.journal==nil{return []Intent{},nil}
	return i.journal.List()
}

// ReconcileAbsent must be called with the state owner lock held and no active job.
func(i *Inventory)ReconcileAbsent(ctx context.Context,repo string,confirmed bool)error{
	s,ok:=i.selections[repo]
	if !ok||i.journal==nil{return errors.New("unknown TrueNAS repository")}
	r:=&Runner{api:i.client,journal:i.journal,repository:repo,selection:s}
	return r.ReconcileAbsent(ctx,confirmed)
}

// Selections returns a copy of the explicitly configured dataset bindings.
func (i *Inventory) Selections() map[string]Selection {
 out:=make(map[string]Selection,len(i.selections))
 for repo,selection:=range i.selections{out[repo]=selection}
 return out
}

// EmergencyFor returns the explicitly approved roots for a repository. If no
// extra list was configured, the existing normal exact dataset is the only
// candidate. Changing this allow-list does not rebind normal history.
func(s Settings)EmergencyFor(repo string)[]Selection{
 if !s.EmergencyMode{return nil}
 if explicit,ok:=s.EmergencySelections[repo];ok{return append([]Selection(nil),explicit...)}
 if v,ok:=s.Selections[repo];ok{return []Selection{v}}
 return nil
}

func(i *Inventory)EnableEmergency(s Settings){
 if !s.EmergencyMode{return}
 i.emergency=map[string][]Selection{}
 for repo:=range i.selections{i.emergency[repo]=s.EmergencyFor(repo)}
 i.emergencyVerify=verifyEmergencyMount
}
func(i *Inventory)EmergencyEnabled()bool{return i.emergency!=nil}
