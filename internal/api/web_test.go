package api

import(
 "net/http"
 "net/http/httptest"
 "strings"
 "testing"
)
func TestEmbeddedWebUIKeepsAPIProtected(t *testing.T){
 f:=setup(t,"/usr/bin/restic")
 for _,path:=range []string{"/","/assets/style.css","/assets/app.js","/assets/progress.js"}{
  w:=httptest.NewRecorder();f.h.ServeHTTP(w,httptest.NewRequest("GET",path,nil))
  if w.Code!=200||w.Header().Get("Content-Security-Policy")==""||w.Header().Get("Cache-Control")!="no-store"{t.Fatal(path,w.Code,w.Header())}
  if strings.Contains(w.Body.String(),testToken){t.Fatal("token exposed")}
 }
 for _,path:=range []string{"/v1/jobs","/v1/repositories","/v1/schedules","/v1/health","/assets/unknown"}{
  request(t,f.h,"GET",path,"","",http.StatusUnauthorized)
 }
 request(t,f.h,"GET","/v1/jobs",testToken,"",200)
}
