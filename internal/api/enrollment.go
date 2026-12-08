package api

import(
 "context"
 "crypto/sha256"
 "crypto/subtle"
 "net/http"
 "strings"

 "github.com/LukaCek/TeraBeckup/internal/enrollment"
)

// Enrollment is opt-in and stages credentials only; does not change any active
// repository or allow arbitrary config paths. Same bearer auth as existing API.
func WithEnrollment(parent context.Context,next http.Handler,m *enrollment.Manager,token string)http.Handler{
 expected:=sha256.Sum256([]byte(token))
 mux:=http.NewServeMux()
 mux.HandleFunc("GET /v1/enrollment",func(w http.ResponseWriter,r *http.Request){respond(w,200,m.Status())})
 mux.HandleFunc("POST /v1/enrollment/start",func(w http.ResponseWriter,r *http.Request){
  if err:=m.Start(parent);err!=nil{fail(w,409,"enrollment_unavailable");return}
  respond(w,202,m.Status())
 })
 mux.HandleFunc("POST /v1/enrollment/cancel",func(w http.ResponseWriter,r *http.Request){m.Cancel();respond(w,202,m.Status())})
 return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  if r.URL.Path!="/v1/enrollment"&&!strings.HasPrefix(r.URL.Path,"/v1/enrollment/"){next.ServeHTTP(w,r);return}
  w.Header().Set("Cache-Control","no-store");w.Header().Set("X-Content-Type-Options","nosniff")
  raw,ok:=strings.CutPrefix(r.Header.Get("Authorization"),"Bearer ")
  sum:=sha256.Sum256([]byte(raw))
  if !ok||len(r.Header.Values("Authorization"))!=1||subtle.ConstantTimeCompare(sum[:],expected[:])!=1{fail(w,401,"unauthorized");return}
  mux.ServeHTTP(w,r)
 })
}
