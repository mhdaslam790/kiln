// Package proto holds the API definition. Regenerate the Go code in gen/
// after changing a .proto file (needs protoc, protoc-gen-go and
// protoc-gen-go-grpc on your PATH):
//
//	go generate ./proto
package proto

//go:generate protoc -I . --go_out=.. --go_opt=module=github.com/mhdaslam790/kiln/examples/grpc --go-grpc_out=.. --go-grpc_opt=module=github.com/mhdaslam790/kiln/examples/grpc todo/v1/todo.proto
