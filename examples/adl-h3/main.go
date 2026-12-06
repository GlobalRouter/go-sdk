package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	globalrouter "github.com/GlobalRouter/go-sdk"
)

func requestBody() globalrouter.GenerationRequest {
	return globalrouter.GenerationRequest{
		Model: "MiniMax-H3", Prompt: "黄昏海边，镜头缓缓推进",
		Duration: globalrouter.Int(3), Resolution: "768p", AspectRatio: "16:9",
		GenerateAudio: globalrouter.Bool(true),
		Provider: &globalrouter.ProviderSelection{
			ProviderID: "adl",
			Options:    map[string]map[string]any{"adl": {"workflow_id": "minimax_h3_lightx2v_no_pic"}},
		},
	}
}

func query(ctx context.Context, client *http.Client, baseURL, apiKey, jobID string) (*globalrouter.VideoGenerationResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/v1/videos/"+url.PathEscape(jobID), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	response, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("视频查询返回 HTTP %d", response.StatusCode)
	}
	var job globalrouter.VideoGenerationResponse
	err = json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&job)
	return &job, err
}

func main() {
	submit := flag.Bool("submit", false, "提交收费生成请求")
	key := flag.String("idempotency-key", "", "本次请求的稳定幂等键")
	flag.Parse()
	if !*submit {
		body, err := json.MarshalIndent(requestBody(), "", "  ")
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(string(body))
		return
	}
	if *key == "" {
		log.Fatal("提交时必须提供 -idempotency-key")
	}
	apiKey := os.Getenv("GLOBALROUTER_API_KEY")
	if apiKey == "" {
		log.Fatal("缺少 GLOBALROUTER_API_KEY")
	}
	baseURL := strings.TrimRight(os.Getenv("GLOBALROUTER_BASE_URL"), "/")
	if baseURL == "" {
		baseURL = "https://api.globalrouter.com"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
	defer cancel()
	client := globalrouter.New(globalrouter.WithAPIKey(apiKey), globalrouter.WithBaseURL(baseURL))
	job, err := client.Videos.Generate(ctx, requestBody(), globalrouter.WithIdempotencyKey(*key),
		globalrouter.WithRequestRetries(globalrouter.RetryConfig{MaxRetries: 0}))
	if err != nil {
		log.Fatal(err)
	}
	httpClient := &http.Client{Timeout: 30 * time.Second}
	for job.Status == "pending" || job.Status == "in_progress" {
		select {
		case <-ctx.Done():
			log.Fatal(ctx.Err())
		case <-time.After(5 * time.Second):
		}
		job, err = query(ctx, httpClient, baseURL, apiKey, job.ID)
		if err != nil {
			log.Fatal(err)
		}
	}
	body, err := json.Marshal(job)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(string(body))
	if job.Status == "completed" {
		fmt.Printf("内容入口：%s/api/v1/videos/%s/content\n", baseURL, url.PathEscape(job.ID))
	}
}
