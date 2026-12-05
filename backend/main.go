package main

import (
	"flag"
	"net"
	"os"

	"google.golang.org/grpc"

	pb "polystrata-backend/pb"
)

func main() {
	addr := flag.String("addr", "localhost:50051", "the address to listen on")
	flag.Parse()

	lis, err := net.Listen("tcp", *addr)
	if err != nil {
		os.Stderr.WriteString("polystrata: listen " + *addr + ": " + err.Error() + "\n")
		os.Exit(1)
	}
	srv := grpc.NewServer()
	pb.RegisterBackendServer(srv, NewBackend())
	if err := srv.Serve(lis); err != nil {
		os.Stderr.WriteString("polystrata: serve: " + err.Error() + "\n")
		os.Exit(1)
	}
}
