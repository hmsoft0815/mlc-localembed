// Copyright (c) 2026 Michael Lechner
// Licensed under the MIT License. See LICENSE file in the project root for full license information.

package embedding

import (
	"fmt"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
)

func dotProduct(a, b []float32) float32 {
	var sum float32
	for i := range a {
		sum += a[i] * b[i]
	}
	return sum
}

func TestSemanticSimilarity(t *testing.T) {
	// Skip if models are not downloaded
	if _, err := os.Stat("../../mlcembed/fast-multilingual-e5-small/model.onnx"); os.IsNotExist(err) {
		t.Skip("Skipping semantic test: model not found in mlcembed/")
	}

	manager := NewManager("../../mlcembed")
	modelName := "multilingual-e5-small"

	// E5 models prefer "query: " and "passage: " prefixes
	documents := []string{
		"passage: The capital of France is Paris.",
		"passage: The weather is sunny and bright today.",
		"passage: Paris is the primary French city and its seat of government.",
	}
	query := "query: Which city is the capital of the French Republic?"

	// 1. Generate Embeddings
	allTexts := append(documents, query)
	embeddings, err := manager.Embed(modelName, allTexts)
	if err != nil {
		t.Fatalf("Failed to generate embeddings: %v", err)
	}

	embDocA := embeddings[0]
	embDocB := embeddings[1]
	embDocC := embeddings[2]
	embQuery := embeddings[3]

	// 2. Calculate Similarities (Dot Product works because vectors are normalized)
	simA := dotProduct(embQuery, embDocA)
	simB := dotProduct(embQuery, embDocB)
	simC := dotProduct(embQuery, embDocC)

	fmt.Printf("\n--- Semantic Similarity Results ---\n")
	fmt.Printf("Query: %s\n", query)
	fmt.Printf("Sim(A) [Paris/Capital]: %.4f\n", simA)
	fmt.Printf("Sim(B) [Weather]:       %.4f\n", simB)
	fmt.Printf("Sim(C) [Paris/Gov]:     %.4f\n", simC)
	fmt.Printf("-----------------------------------\n")

	// 3. Assertions
	assert.Greater(t, simA, simB, "A (Paris) should be more similar to query than B (Weather)")
	assert.Greater(t, simC, simB, "C (Paris Gov) should be more similar to query than B (Weather)")

	// C is often even more similar than A due to the word 'government'
	assert.Greater(t, simC, float32(0.8), "High similarity expected for semantically identical content")
}

func TestQwen3SemanticSimilarity(t *testing.T) {
	if _, err := os.Stat("../../mlcembed/models--Qwen--Qwen3-Embedding-0.6B/model.onnx"); os.IsNotExist(err) {
		t.Skip("Skipping Qwen3 semantic test: model not found in mlcembed/")
	}

	tk, err := NewTokenizer("../../mlcembed/models--Qwen--Qwen3-Embedding-0.6B/tokenizer.json")
	if err != nil {
		t.Fatalf("tokenizer: %v", err)
	}
	ids, _, _, _ := tk.EncodeDynamic("The capital of China is Beijing.", 512, true)
	fmt.Printf("Qwen3 tokens (%d): %v (last=%d, expect 151643)\n", len(ids), ids, ids[len(ids)-1])
	tk.Close()

	manager := NewManager("../../mlcembed")
	defer manager.Close()

	modelName := "Qwen/Qwen3-Embedding-0.6B"
	manager.SetModelConfig(modelName, "model.onnx", 1024)
	manager.SetPoolingConfig(modelName, "last_token")
	manager.SetOnnxOptions(12, 4)

	q1 := "Instruct: Given a web search query, retrieve relevant passages that answer the query\nQuery:What is the capital of China?"
	q2 := "Instruct: Given a web search query, retrieve relevant passages that answer the query\nQuery:Explain gravity"
	d1 := "The capital of China is Beijing."
	d2 := "Gravity is a force that attracts two bodies towards each other. It gives weight to physical objects and is responsible for the movement of planets around the sun."

	embs, err := manager.Embed(modelName, []string{q1, q2, d1, d2})
	if err != nil {
		t.Fatalf("Failed to generate Qwen3 embeddings: %v", err)
	}

	assert.Len(t, embs, 4)
	assert.Len(t, embs[0], 1024)

	s11 := dotProduct(embs[0], embs[2])
	s12 := dotProduct(embs[0], embs[3])
	s21 := dotProduct(embs[1], embs[2])
	s22 := dotProduct(embs[1], embs[3])

	fmt.Printf("\n--- Qwen3-Embedding-0.6B Reference Benchmark ---\n")
	fmt.Printf("[q1, d1]=%.4f (FP32 ref 0.7646)  [q1, d2]=%.4f (FP32 ref 0.1414)\n", s11, s12)
	fmt.Printf("[q2, d1]=%.4f (FP32 ref 0.1355)  [q2, d2]=%.4f (FP32 ref 0.6000)\n", s21, s22)
	fmt.Printf("------------------------------------------------\n")

	assert.Greater(t, s11, s12, "China query should match Beijing over Gravity")
	assert.Greater(t, s22, s21, "Gravity query should match Gravity over Beijing")
	assert.Greater(t, s11, float32(0.65), "Strong match expected for China->Beijing")
	assert.Greater(t, s22, float32(0.50), "Strong match expected for Gravity")
}

func TestEmbeddingGemmaSemanticSimilarity(t *testing.T) {
	if _, err := os.Stat("../../mlcembed/models--google--embeddinggemma-300m/model_quantized.onnx"); os.IsNotExist(err) {
		t.Skip("Skipping EmbeddingGemma semantic test: model not found in mlcembed/")
	}

	manager := NewManager("../../mlcembed")
	defer manager.Close()

	modelName := "google/embeddinggemma-300m"
	manager.SetModelConfig(modelName, "onnx/model_quantized.onnx", 768)
	manager.SetOnnxOptions(12, 4)

	query := "task: search result | query: Which planet is known as the Red Planet?"
	docs := []string{
		"title: none | text: Venus is often called Earth's twin because of its similar size and proximity.",
		"title: none | text: Mars, known for its reddish appearance, is often referred to as the Red Planet.",
		"title: none | text: Jupiter, the largest planet in our solar system, has a prominent red spot.",
		"title: none | text: Saturn, famous for its rings, is sometimes mistaken for the Red Planet.",
	}

	embs, err := manager.Embed(modelName, append([]string{query}, docs...))
	if err != nil {
		t.Fatalf("Failed to generate EmbeddingGemma embeddings: %v", err)
	}

	assert.Len(t, embs, 5)
	assert.Len(t, embs[0], 768)

	simVenus := dotProduct(embs[0], embs[1])
	simMars := dotProduct(embs[0], embs[2])
	simJupiter := dotProduct(embs[0], embs[3])
	simSaturn := dotProduct(embs[0], embs[4])

	fmt.Printf("\n--- EmbeddingGemma-300M Reference Benchmark ---\n")
	fmt.Printf("Venus=%.4f (ref 0.3011)  Mars=%.4f (ref 0.6359)  Jupiter=%.4f (ref 0.4930)  Saturn=%.4f (ref 0.4889)\n",
		simVenus, simMars, simJupiter, simSaturn)
	fmt.Printf("-----------------------------------------------\n")

	assert.Greater(t, simMars, simJupiter, "Mars should rank above Jupiter")
	assert.Greater(t, simMars, simSaturn, "Mars should rank above Saturn")
	assert.Greater(t, simMars, simVenus, "Mars should rank above Venus")
	assert.Greater(t, simMars, float32(0.55), "Strong match expected for Red Planet -> Mars")
}
