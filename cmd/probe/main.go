package main

import (
	"context"
	"fmt"
	"time"

	"putra-trade/internal/config"
	"putra-trade/internal/mlclient"
)

func main() {
	c, err := mlclient.New(config.MLConfig{Addr: "127.0.0.1:50051", PredictTimeout: 5 * time.Second})
	if err != nil {
		fmt.Println("new:", err)
		return
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	tickers, err := c.ListModels(ctx)
	fmt.Println("tickers:", tickers, "err:", err)
	for _, t := range tickers {
		info, err := c.GetModelInfo(ctx, t)
		fmt.Printf("info %s: %+v err=%v\n", t, info, err)
	}
}
