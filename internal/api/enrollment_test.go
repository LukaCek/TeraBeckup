package api
import("context";"testing";"github.com/LukaCek/TeraBeckup/internal/enrollment")
func TestEnrollmentAuth(t *testing.T){
 f:=setup(t,"/usr/bin/restic")
 m,err:=enrollment.New(t.TempDir(),"/nonexistent");if err!=nil{t.Fatal(err)}
 h:=WithEnrollment(context.Background(),f.h,m,testToken)
 request(t,h,"GET","/v1/enrollment","","",401)
 request(t,h,"POST","/v1/enrollment/start","","",401)
 request(t,h,"GET","/v1/enrollment",testToken,"",200)
 request(t,h,"POST","/v1/enrollment/cancel",testToken,"",202)
 request(t,f.h,"GET","/v1/enrollment",testToken,"",404)
}
