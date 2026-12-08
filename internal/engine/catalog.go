package engine

import(
 "bytes"
 "encoding/json"
 "errors"
 "sort"
 "strings"

 "github.com/LukaCek/TeraBeckup/internal/store"
)
const maxCatalogBytes=8*1024*1024
type catalogWriter struct{buf bytes.Buffer;overflow bool}
func(w *catalogWriter)Write(p []byte)(int,error){
 if !w.overflow{
  if len(p)>maxCatalogBytes-w.buf.Len(){w.overflow=true;w.buf.Reset()}else{_,_=w.buf.Write(p)}
 }
 return len(p),nil
}
func(w *catalogWriter)entries()([]store.SnapshotEntry,error){
 bad:=errors.New("invalid or oversized snapshot catalog")
 if w.overflow||!strings.HasPrefix(strings.TrimSpace(w.buf.String()),"["){return nil,bad}
 var rows []store.SnapshotEntry
 if err:=json.Unmarshal(w.buf.Bytes(),&rows);err!=nil||rows==nil||len(rows)>store.MaxCatalogEntries{return nil,bad}
 seen:=make(map[string]bool,len(rows))
 for _,r:=range rows{
  if !store.ValidSnapshot(r.ID)||r.Time.IsZero()||r.Time.Year()<1||r.Time.Year()>9999||seen[r.ID]{return nil,bad}
  seen[r.ID]=true
 }
 sort.Slice(rows,func(i,j int)bool{if rows[i].Time.Equal(rows[j].Time){return rows[i].ID<rows[j].ID};return rows[i].Time.After(rows[j].Time)})
 return rows,nil
}
