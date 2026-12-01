// README — HelpHive, a fictional help-desk company.
//
// HelpHive runs a support desk. Each support ticket flows through three
// services:
//
//  1. Firestore — stores the ticket document (tickets/1): the customer's
//     prompt and the detected category.
//  2. Gemini — a fixture model (gemini-2.0-flash) reads the ticket, answers
//     with a reply, and is exercised through three surfaces: generateContent
//     (with an injected 429 and one retry), streamGenerateContent (chunked)
//     and countTokens.
//  3. Logging — the bot writes one structured log entry (severity INFO,
//     JSON payload carrying the token count) after counting tokens, and a
//     read-back verifies it lands through the REST client from the same
//     official SDK (logging service is REST-only in this emulator, so the
//     real high-level gRPC client is not used).
//
// One test runs the whole flow against the emulator: it creates the ticket
// with the real Firestore SDK, drives the Gemini fixture through the real
// genai SDK, writes the log entry with the generated REST client from the
// official logging SDK, and asserts the ticket, the joined stream, the
// token count and the log entry all round-trip.

package gcplocaltest

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
	vkit "cloud.google.com/go/logging/apiv2"
	"cloud.google.com/go/logging/apiv2/loggingpb"
	"google.golang.org/api/iterator"
	"google.golang.org/api/option"
	"google.golang.org/genai"
	loggingtype "google.golang.org/genproto/googleapis/logging/type"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestScenarioSupportBot(t *testing.T) {
	// Temp config: a Gemini fixture with one failFirst 429 rule, plus the
	// default Firestore and Logging services.
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "gcp-local.yaml")
	cfgBody := "project: local-project\nstate: memory\nservices:\n" +
		"  gemini:\n" +
		"    models:\n" +
		"      - name: gemini-2.0-flash\n" +
		"        reply: \"Please check your email\"\n" +
		"        chunks: 3\n" +
		"        countTokens: 42\n" +
		"    failFirst:\n" +
		"      - model: gemini-2.0-flash\n" +
		"        status: 429\n" +
		"        count: 1\n" +
		"        retryDelay: 5s\n"
	if err := os.WriteFile(cfgPath, []byte(cfgBody), 0o644); err != nil {
		t.Fatal(err)
	}

	em := startWithConfig(t, cfgPath)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// 1. Firestore: the bot's ticket.
	fsClient := newFirestore(t, em)
	ticket := fsClient.Collection("tickets").Doc("1")
	_, err := ticket.Set(ctx, map[string]any{
		"prompt":   "Where is my order?",
		"category": "billing",
	})
	if err != nil {
		t.Fatalf("create ticket: %v", err)
	}

	snap, err := ticket.Get(ctx)
	if err != nil {
		t.Fatalf("read ticket: %v", err)
	}
	data := snap.Data()
	if data["prompt"] != "Where is my order?" {
		t.Fatalf("ticket prompt = %v, want %q", data["prompt"], "Where is my order?")
	}

	// 2. Bot: generate the reply through the Gemini fixture, with one retry
	// against the injected 429. The SDK defaults to the v1 surface, and the
	// root path is the SDK's "models/<id>:generateContent" template.
	genaiClient, err := genai.NewClient(ctx, &genai.ClientConfig{
		APIKey:  "test-key",
		Backend: genai.BackendGeminiAPI,
		HTTPOptions: genai.HTTPOptions{
			BaseURL: "http://" + em.Host,
		},
	})
	if err != nil {
		t.Fatalf("genai client: %v", err)
	}

	contents := []*genai.Content{
		{Role: "user", Parts: []*genai.Part{{Text: "Where is my order?"}}},
	}

	var reply string
	attempts := 0
	for {
		attempts++
		resp, err := genaiClient.Models.GenerateContent(ctx, "gemini-2.0-flash", contents, nil)
		if err != nil {
			if attempts >= 2 {
				t.Fatalf("generateContent failed after %d attempts: %v", attempts, err)
			}
			var apiErr genai.APIError
			if !errors.As(err, &apiErr) {
				t.Fatalf("generateContent error is not genai.APIError: %T: %v", err, err)
			}
			if apiErr.Code != 429 || apiErr.Status != "RESOURCE_EXHAUSTED" {
				t.Fatalf("injected failure = %+v, want 429/RESOURCE_EXHAUSTED", apiErr)
			}
			foundRetryInfo := false
			for _, d := range apiErr.Details {
				typ, _ := d["@type"].(string)
				delay, _ := d["retryDelay"].(string)
				if strings.Contains(typ, "google.rpc.RetryInfo") && delay == "5s" {
					foundRetryInfo = true
				}
			}
			if !foundRetryInfo {
				t.Fatalf("details missing RetryInfo retryDelay 5s: %+v", apiErr.Details)
			}
			continue
		}
		if len(resp.Candidates) != 1 {
			t.Fatalf("candidates = %d, want 1", len(resp.Candidates))
		}
		if resp.Candidates[0].Content == nil || len(resp.Candidates[0].Content.Parts) != 1 {
			t.Fatalf("candidates[0] = %+v, want one text part", resp.Candidates[0])
		}
		reply = resp.Candidates[0].Content.Parts[0].Text
		break
	}
	if attempts != 2 {
		t.Errorf("attempts = %d, want 2 (1 injected failure + 1 retry)", attempts)
	}

	// Write the reply back to the ticket with Merge, so prompt and category survive.
	_, err = ticket.Set(ctx, map[string]any{"reply": reply}, firestore.MergeAll)
	if err != nil {
		t.Fatalf("set reply: %v", err)
	}
	snap, err = ticket.Get(ctx)
	if err != nil {
		t.Fatalf("read ticket after reply: %v", err)
	}
	data = snap.Data()
	if data["reply"] != "Please check your email" {
		t.Errorf("ticket reply = %v, want %q", data["reply"], "Please check your email")
	}
	if data["prompt"] != "Where is my order?" || data["category"] != "billing" {
		t.Errorf("ticket lost fields on merge: %+v", data)
	}

	// 3. Bot: stream the same reply and join the chunks.
	var joined strings.Builder
	for resp, err := range genaiClient.Models.GenerateContentStream(ctx, "gemini-2.0-flash", contents, nil) {
		if err != nil {
			t.Fatalf("streamGenerateContent: %v", err)
		}
		if len(resp.Candidates) != 1 || resp.Candidates[0].Content == nil {
			continue
		}
		for _, part := range resp.Candidates[0].Content.Parts {
			joined.WriteString(part.Text)
		}
	}
	if got := joined.String(); got != "Please check your email" {
		t.Errorf("joined stream = %q, want %q", got, "Please check your email")
	}

	// 4. Bot: count tokens, then write one structured log entry.
	tokenResp, err := genaiClient.Models.CountTokens(ctx, "gemini-2.0-flash", contents, nil)
	if err != nil {
		t.Fatalf("countTokens: %v", err)
	}
	if tokenResp.TotalTokens != 42 {
		t.Errorf("totalTokens = %d, want 42", tokenResp.TotalTokens)
	}

	// 5. Write the structured log entry. The logging service is REST-only
	// in this emulator; the official gRPC logging client (and the logadmin
	// iterator) cannot dial it, so the generated REST client from the same
	// official SDK is used — the official wire format for the log surface.
	restClient, err := vkit.NewRESTClient(ctx,
		option.WithEndpoint("http://"+em.Host),
		option.WithoutAuthentication(),
	)
	if err != nil {
		t.Fatalf("logging client: %v", err)
	}
	payload, err := structpb.NewStruct(map[string]any{"tokenCount": tokenResp.TotalTokens})
	if err != nil {
		t.Fatalf("payload struct: %v", err)
	}
	_, err = restClient.WriteLogEntries(ctx, &loggingpb.WriteLogEntriesRequest{
		LogName: "projects/local-project/logs/support-bot",
		Entries: []*loggingpb.LogEntry{
			{
				Severity: loggingtype.LogSeverity_INFO,
				Payload:  &loggingpb.LogEntry_JsonPayload{JsonPayload: payload},
			},
		},
	})
	if err != nil {
		t.Fatalf("log write: %v", err)
	}
	if err := restClient.Close(); err != nil {
		t.Fatalf("logging client close: %v", err)
	}

	// 6. Read-back: the entry must be visible with INFO severity and the
	// token count in the JSON payload.
	readbackClient, err := vkit.NewRESTClient(ctx,
		option.WithEndpoint("http://"+em.Host),
		option.WithoutAuthentication(),
	)
	if err != nil {
		t.Fatalf("readback client: %v", err)
	}
	defer func() { _ = readbackClient.Close() }()
	it := readbackClient.ListLogEntries(ctx, &loggingpb.ListLogEntriesRequest{
		Filter: `severity = "INFO"`,
	})
	var found bool
	for {
		entry, err := it.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			t.Fatalf("list entries: %v", err)
		}
		if entry.GetSeverity() != loggingtype.LogSeverity_INFO {
			continue
		}
		p := entry.GetJsonPayload()
		if p == nil {
			continue
		}
		v, ok := p.GetFields()["tokenCount"]
		if !ok {
			continue
		}
		if int(v.GetNumberValue()) == 42 {
			found = true
			break
		}
	}
	if !found {
		t.Error("no INFO log entry with tokenCount 42 found")
	}
}
