package truenas

import(
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var ErrMount=errors.New("read-only ZFS mount identity could not be verified")

var mountEscapes=strings.NewReplacer(`\040`," ",`\011`,"\t",`\012`,"\n",`\134`,`\`)

func readOnly(options string)bool{
	for _,s:=range strings.Split(options,","){if s=="ro"{return true}}
	return false
}

// Require exact mountpoint, filesystem root, ZFS type, expected source and
// per-mount read-only flag. A matching ordinary folder is not enough.
func verifyMountinfo(r io.Reader,path,source string)error{
	scanner:=bufio.NewScanner(r)
	scanner.Buffer(make([]byte,4096),1024*1024)
	matches:=0
	valid:=false
	for scanner.Scan(){
		left,right,ok:=strings.Cut(scanner.Text()," - ")
		if !ok{continue}
		a,b:=strings.Fields(left),strings.Fields(right)
		if len(a)<6||len(b)<3{continue}
		if mountEscapes.Replace(a[4])!=path{continue}
		matches++
		valid=a[3]=="/"&&b[0]=="zfs"&&mountEscapes.Replace(b[1])==source&&readOnly(a[5])
	}
	if scanner.Err()!=nil||matches!=1||!valid{return ErrMount}
	return nil
}

func verifyLocalMount(path,source string)error{
	real,err:=filepath.EvalSymlinks(path);if err!=nil||real!=path{return ErrMount}
	info,err:=os.Stat(path);if err!=nil||!info.IsDir(){return ErrMount}
	f,err:=os.Open("/proc/self/mountinfo");if err!=nil{return ErrMount};defer f.Close()
	return verifyMountinfo(f,path,source)
}
