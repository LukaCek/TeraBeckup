package api

import (
 "embed"
 "net/http"
)

// Assets are compiled into the existing Go binary. They contain no runtime
// configuration or credentials. All /v1 routes retain bearer authentication.
// No external script, CDN, storage or cookie is required.
//
//go:embed web/index.html web/style.css web/app.js web/progress.js
var webAssets embed.FS

func withWebUI(protected http.Handler) http.Handler {
 mux:=http.NewServeMux()
 for _,asset:=range []struct{route,file,contentType string}{
  {"/{$}","web/index.html","text/html; charset=utf-8"},
  {"/assets/style.css","web/style.css","text/css; charset=utf-8"},
  {"/assets/app.js","web/app.js","text/javascript; charset=utf-8"},
  {"/assets/progress.js","web/progress.js","text/javascript; charset=utf-8"},
 }{
  body,err:=webAssets.ReadFile(asset.file)
  if err!=nil{panic(err)}
  mux.HandleFunc("GET "+asset.route,func(w http.ResponseWriter,r *http.Request){
   w.Header().Set("Content-Type",asset.contentType)
   w.Header().Set("Cache-Control","no-store")
   w.Header().Set("X-Content-Type-Options","nosniff")
   w.Header().Set("X-Frame-Options","DENY")
   w.Header().Set("Referrer-Policy","no-referrer")
   w.Header().Set("Content-Security-Policy","default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
   if r.Method!="HEAD"{_,_=w.Write(body)}
  })
 }
 mux.Handle("/",protected)
 return mux
}
