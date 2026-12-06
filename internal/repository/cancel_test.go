package repository

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LukaCek/TeraBeckup/internal/store"
)

type cancelWriter struct{buffer bytes.Buffer; cancel context.CancelFunc}
func(w *cancelWriter)Write(p []byte)(int,error){
	n,err:=w.buffer.Write(p)
	if strings.Contains(w.buffer.String(),"ready"){w.cancel()}
	return n,err
}

func TestGracefulCancel(t *testing.T){
	c:=fixture(t)
	script:=filepath.Join(filepath.Dir(c.PasswordFile),"fake-restic")
	if err:=os.WriteFile(script,[]byte("#!/bin/sh\ntrap 'echo graceful; exit 0' INT\necho ready\nwhile :; do sleep 0.1; done\n"),0700);err!=nil{t.Fatal(err)}
	m,err:=New(c,script,"");if err!=nil{t.Fatal(err)}
	m.grace=3*time.Second
	ctx,deadline:=context.WithTimeout(context.Background(),8*time.Second);defer deadline()
	ctx,cancel:=context.WithCancel(ctx);defer cancel()
	w:=&cancelWriter{cancel:cancel}
	err=m.Run(ctx,job(c,store.Check,1),w)
	if !errors.Is(err,context.Canceled)||!strings.Contains(w.buffer.String(),"graceful"){t.Fatalf("cancel: %v output=%q",err,w.buffer.String())}
}
