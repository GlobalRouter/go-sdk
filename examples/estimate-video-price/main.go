package main

import (
	"context"
	"fmt"
	"log"
	"os"

	globalrouter "github.com/GlobalRouter/go-sdk"
)

func main() {
	apiKey := os.Getenv("GLOBALROUTER_API_KEY")
	model := os.Getenv("GLOBALROUTER_VIDEO_MODEL")
	resolution := os.Getenv("GLOBALROUTER_VIDEO_RESOLUTION")
	if apiKey == "" {
		log.Fatal("set GLOBALROUTER_API_KEY")
	}

	client := globalrouter.New(globalrouter.WithAPIKey(apiKey))
	options := []globalrouter.RequestOption{}
	if strategy := os.Getenv("GLOBALROUTER_ROUTING_STRATEGY"); strategy != "" {
		options = append(
			options,
			globalrouter.WithHeader("X-Routing-Strategy", strategy),
		)
	}
	estimate, err := client.Videos.EstimatePrice(
		context.Background(),
		globalrouter.VideoPriceEstimateRequest{
			Model:      model,
			Resolution: resolution,
		},
		options...,
	)
	if err != nil {
		log.Fatal(err)
	}
	for _, price := range estimate.Data {
		fmt.Printf("model=%s resolution=%s unit_price=%s estimated_unit_price=%s billing_unit=%s\n",
			price.Model, price.Resolution, price.UnitPrice, price.EstimatedUnitPrice, price.BillingUnit)
	}
}
