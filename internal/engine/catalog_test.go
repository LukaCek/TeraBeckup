package engine
import("strings";"testing";"context";"fmt";"io";"github.com/LukaCek/TeraBeckup/internal/store")
func TestCatalogParser(t *testing.T){
 id:=strings.Repeat("a",64)
 for _,raw:=range []string{"null","{}","[] garbage","[{}]","[{\"id\":\"bad\",\"time\":\"2026-01-01T00:00:00Z\"}]"}{
  var w catalogWriter;w.Write([]byte(raw));if _,err:=w.entries();err==nil{t.Fatal("accepted",raw)}
 }
 var w catalogWriter
 w.Write([]byte(fmt.Sprintf(`[{"id":"%s","time":"2026-01-01T00:00:00Z","paths":["private"]}]`,id)))
 entries,err:=w.entries();if err!=nil||len(entries)!=1||entries[0].ID!=id{t.Fatal(entries,err)}
 var huge catalogWriter;huge.Write(make([]byte,maxCatalogBytes+1));if _,err:=huge.entries();err==nil{t.Fatal("accepted overflow")}
}
func TestCatalogPublishedOnlyOnSuccess(t *testing.T){
 s:=open(t);ctx:=context.Background();id:=strings.Repeat("a",64)
 j,err:=s.Enqueue(ctx,store.Spec{Repository:"test",Kind:store.Catalog});if err!=nil{t.Fatal(err)}
 j,ok,err:=s.Claim(ctx);if err!=nil||!ok{t.Fatal(j,ok,err)}
 r:=runnerFunc(func(ctx context.Context,j store.Job,w io.Writer)error{fmt.Fprintf(w,`[{"id":"%s","time":"2026-01-01T00:00:00Z"}]`,id);return nil})
 e:=New(s,map[string]Runner{"test":r});if err:=e.execute(ctx,j);err!=nil{t.Fatal(err)}
 got,err:=s.SnapshotCatalog(ctx,"test");if err!=nil||got.JobID!=j.ID||len(got.Entries)!=1||got.Entries[0].ID!=id{t.Fatal(got,err)}
 next,err:=s.Enqueue(ctx,store.Spec{Repository:"test",Kind:store.Catalog});if err!=nil{t.Fatal(err)}
 next,ok,err=s.Claim(ctx);if err!=nil||!ok{t.Fatal(next,ok,err)}
 e=New(s,map[string]Runner{"test":runnerFunc(func(ctx context.Context,j store.Job,w io.Writer)error{io.WriteString(w,"not json");return nil})})
 if err:=e.execute(ctx,next);err!=nil{t.Fatal(err)}
 got,err=s.SnapshotCatalog(ctx,"test");if err!=nil||got.JobID!=j.ID{t.Fatal(got,err)}
 result,err:=s.Get(ctx,next.ID);if err!=nil||result.State!=store.Failed||result.ResultCode!="catalog_invalid"{t.Fatal(result,err)}
}
