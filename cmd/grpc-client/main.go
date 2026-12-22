package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"time"

	ordersv1 "example.com/order-service/gen/orders/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/encoding/protojson"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	address := flag.String(
		"address",
		"localhost:9090",
		"gRPC server address",
	)

	orderID := flag.Int64(
		"id",
		1,
		"order ID",
	)

	history := flag.Bool(
		"history",
		false,
		"request order history",
	)

	flag.Parse()

	conn, err := grpc.NewClient(*address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return err
	}
	defer conn.Close()

	client := ordersv1.NewOrderServiceClient(conn)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if *history {
		response, err := client.GetOrderHistory(ctx, &ordersv1.GetOrderHistoryRequest{
			Id: *orderID,
		})
		if err != nil {
			return err
		}
		fmt.Println(protojson.Format(response))
		return nil
	}

	response, err := client.GetOrder(ctx, &ordersv1.GetOrderRequest{
		Id: *orderID,
	})
	if err != nil {
		return err
	}

	fmt.Println(protojson.Format(response))
	return nil
}
