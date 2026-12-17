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
	if apiKey == "" || model == "" || resolution == "" {
		log.Fatal(
			"set GLOBALROUTER_API_KEY, GLOBALROUTER_VIDEO_MODEL, and " +
				"GLOBALROUTER_VIDEO_RESOLUTION",
		)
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
	fmt.Printf(
		"estimated_unit_price=%s billing_unit=%s\n",
		estimate.EstimatedUnitPrice,
		estimate.BillingUnit,
	)
}
