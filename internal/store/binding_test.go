package store
import("context";"errors";"path/filepath";"strings";"testing")
func TestRepositoryBindings(t *testing.T){
	s:=openTest(t,filepath.Join(t.TempDir(),"state"));ctx:=context.Background()
	b:=Binding{ID:"test",Fingerprint:strings.Repeat("a",64),LocationHash:strings.Repeat("b",64)}
	if err:=s.BindRepositories(ctx,[]Binding{b});err!=nil{t.Fatal(err)}
	if err:=s.BindRepositories(ctx,[]Binding{b});err!=nil{t.Fatal(err)}
	c:=b;c.Fingerprint=strings.Repeat("c",64)
	if err:=s.BindRepositories(ctx,[]Binding{c});!errors.Is(err,ErrRepositoryChanged){t.Fatal(err)}
	c=b;c.ID="alias"
	if err:=s.BindRepositories(ctx,[]Binding{c});!errors.Is(err,ErrRepositoryChanged){t.Fatal(err)}
}
