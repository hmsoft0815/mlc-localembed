// Copyright (c) 2026 Michael Lechner
// Licensed under the MIT License. See LICENSE file in the project root for full license information.

package embedding

import (
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	ort "github.com/yalue/onnxruntime_go"
)

// findOnnxRuntime searches for the ONNX runtime library in common locations.
// It checks the ONNX_PATH environment variable first, then searches relative paths
// and standard system locations.
func findOnnxRuntime() string {
	onnxPath := os.Getenv("ONNX_PATH")
	if onnxPath != "" {
		return onnxPath
	}

	var libName string
	switch runtime.GOOS {
	case "darwin":
		libName = "libonnxruntime.dylib"
	case "windows":
		libName = "onnxruntime.dll"
	default:
		libName = "libonnxruntime.so"
	}

	// Search paths
	searchPaths := []string{
		libName,
		filepath.Join("..", libName),
		filepath.Join("..", "..", libName),
		filepath.Join("..", "..", "..", libName),
		filepath.Join("bin", libName),
		// RPM standard paths
		filepath.Join("/usr/lib64/localembed", libName),
		filepath.Join("/usr/lib/localembed", libName),
		"/usr/local/lib/" + libName,
	}

	// Add relative path from binary directory
	if exePath, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exePath)
		// Check if lib is next to binary or in ../lib/localembed (typical for RPM)
		searchPaths = append(searchPaths, filepath.Join(exeDir, libName))
		searchPaths = append(searchPaths, filepath.Join(exeDir, "..", "lib64", "localembed", libName))
		searchPaths = append(searchPaths, filepath.Join(exeDir, "..", "lib", "localembed", libName))
		searchPaths = append(searchPaths, filepath.Join(exeDir, "..", "..", libName))
	}

	for _, p := range searchPaths {
		if _, err := os.Stat(p); err == nil {
			if absPath, err := filepath.Abs(p); err == nil {
				return absPath
			}
			return p
		}
	}
	return ""
}

// Embedder defines an interface for model execution, allowing for different
// implementation strategies (e.g., ONNX, specialized hardware).
type Embedder interface {
	// Embed generates normalized embedding vectors for the provided documents.
	Embed(documents []string) ([][]float32, error)
	// Close releases resources associated with the embedder.
	Close() error
	// SetPooling configures the pooling strategy ("mean", "cls", or "last_token").
	SetPooling(pooling string)
}

// CustomEmbedder implements manual ONNX execution for transformer models.
// It handles tokenization, dynamic-length tensor preparation, and pooling of the results.
type CustomEmbedder struct {
	tokenizer      *TokenizerWrapper
	session        *ort.DynamicAdvancedSession
	inputNames     []string
	outputName     string
	isPooledOutput bool
	dim            int
	maxLen         int
	pooling        string // "mean", "cls", or "last_token"

	mu sync.Mutex
}

func (e *CustomEmbedder) SetPooling(pooling string) {
	e.pooling = pooling
}

func (e *CustomEmbedder) Embed(docs []string) ([][]float32, error) {
	if len(docs) == 0 {
		return nil, fmt.Errorf("no documents provided")
	}

	// Protect session execution
	e.mu.Lock()
	defer e.mu.Unlock()

	preserveLast := e.pooling == "last_token" || e.pooling == "last"
	results := make([][]float32, len(docs))
	for idx, doc := range docs {
		if doc == "" {
			return nil, fmt.Errorf("empty document at index %d", idx)
		}

		ids, mask, typeIds, err := e.tokenizer.EncodeDynamic(doc, e.maxLen, preserveLast)
		if err != nil {
			return nil, fmt.Errorf("failed to encode document at index %d: %w", idx, err)
		}

		seqLen := len(ids)
		inputShape := ort.NewShape(1, int64(seqLen))
		inTensors := make([]ort.ArbitraryTensor, 0, len(e.inputNames))
		destroyTensors := func(ts []ort.ArbitraryTensor) {
			for _, t := range ts {
				if t != nil {
					t.Destroy()
				}
			}
		}

		var tensorErr error
		for _, name := range e.inputNames {
			var t ort.ArbitraryTensor
			switch name {
			case "input_ids":
				t, tensorErr = ort.NewTensor(inputShape, ids)
			case "attention_mask":
				t, tensorErr = ort.NewTensor(inputShape, mask)
			case "token_type_ids":
				t, tensorErr = ort.NewTensor(inputShape, typeIds)
			case "position_ids":
				posIds := make([]int64, seqLen)
				for i := range posIds {
					posIds[i] = int64(i)
				}
				t, tensorErr = ort.NewTensor(inputShape, posIds)
			default:
				tensorErr = fmt.Errorf("unsupported ONNX input %q", name)
			}
			if tensorErr != nil {
				destroyTensors(inTensors)
				return nil, fmt.Errorf("failed to create %s tensor for document %d: %w", name, idx, tensorErr)
			}
			inTensors = append(inTensors, t)
		}

		var outputShape ort.Shape
		var outputData []float32
		if e.isPooledOutput {
			outputShape = ort.NewShape(1, int64(e.dim))
			outputData = make([]float32, e.dim)
		} else {
			outputShape = ort.NewShape(1, int64(seqLen), int64(e.dim))
			outputData = make([]float32, seqLen*e.dim)
		}
		tOut, err := ort.NewTensor(outputShape, outputData)
		if err != nil {
			destroyTensors(inTensors)
			return nil, fmt.Errorf("failed to create output tensor for document %d: %w", idx, err)
		}

		runErr := e.session.Run(inTensors, []ort.ArbitraryTensor{tOut})
		destroyTensors(inTensors)
		tOut.Destroy()
		if runErr != nil {
			return nil, fmt.Errorf("ONNX execution failed for document %d: %w", idx, runErr)
		}

		embedding := make([]float32, e.dim)

		if e.isPooledOutput {
			// Model outputs pre-pooled sentence_embedding directly (e.g. EmbeddingGemma)
			copy(embedding, outputData[0:e.dim])
		} else {
			switch e.pooling {
			case "cls":
				// [CLS] Pooling: Take the first token vector
				copy(embedding, outputData[0:e.dim])
			case "last_token", "last":
				// Last-Token Pooling: Take the last active token vector (e.g. Qwen3 causal embeddings)
				lastIdx := seqLen - 1
				for i := seqLen - 1; i >= 0; i-- {
					if mask[i] == 1 {
						lastIdx = i
						break
					}
				}
				offset := lastIdx * e.dim
				copy(embedding, outputData[offset:offset+e.dim])
			default:
				// Masked Mean Pooling
				var activeTokens float32 = 0
				for i := 0; i < seqLen; i++ {
					if mask[i] == 1 {
						activeTokens++
						offset := i * e.dim
						for j := 0; j < e.dim; j++ {
							embedding[j] += outputData[offset+j]
						}
					}
				}

				if activeTokens > 0 {
					// 1. Average (Mean)
					for j := 0; j < e.dim; j++ {
						embedding[j] /= activeTokens
					}
				}
			}
		}

		// 2. L2 Normalize
		var normSum float64 = 0
		for j := 0; j < e.dim; j++ {
			normSum += float64(embedding[j]) * float64(embedding[j])
		}
		norm := float32(math.Sqrt(normSum))

		if norm > 0 {
			for j := 0; j < e.dim; j++ {
				embedding[j] /= norm
			}
		}

		results[idx] = embedding
	}
	return results, nil
}

func (e *CustomEmbedder) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.tokenizer != nil {
		e.tokenizer.Close()
	}
	if e.session == nil {
		return nil
	}
	return e.session.Destroy()
}

// loadedModel tracks a loaded embedder instance along with its last-used
// timestamp and active in-flight request count so idle unloading never closes
// a session while inference is running.
type loadedModel struct {
	embedder Embedder
	lastUsed time.Time
	inFlight int
}

// Manager handles multiple models
type Manager struct {
	cacheDir         string
	models           map[string]*loadedModel
	mu               sync.RWMutex
	onnxIntraThreads int
	onnxInterThreads int
	useGPU           bool
	gpuEP            string            // specific EP if desired: "cuda", "coreml", "tensorrt", "directml"
	configFiles      map[string]string // model name -> custom filename
	configDims       map[string]int    // model name -> dimension
	poolingConfigs   map[string]string // model name -> pooling strategy
	aliases          map[string]string // alias -> primary name
	lruCache         *LRUCache

	idleTimeout time.Duration
	reaperStop  chan struct{}
	reaperDone  chan struct{}
}

func NewManager(cacheDir string) *Manager {
	// If cacheDir is relative (like "./mlcembed"), we should ensure it's found
	// even if running from 'bin/'.
	if cacheDir != "" && !filepath.IsAbs(cacheDir) {
		if _, err := os.Stat(cacheDir); os.IsNotExist(err) {
			parentCache := filepath.Join("..", cacheDir)
			if _, err := os.Stat(parentCache); err == nil {
				cacheDir = parentCache
			}
		}
	}

	return &Manager{
		cacheDir:       cacheDir,
		models:         make(map[string]*loadedModel),
		configFiles:    make(map[string]string),
		configDims:     make(map[string]int),
		poolingConfigs: make(map[string]string),
		aliases:        make(map[string]string),
	}
}

// SetIdleTimeout configures automatic unloading of idle models after the given
// duration. A zero or negative duration disables automatic unloading.
func (m *Manager) SetIdleTimeout(timeout time.Duration) {
	interval := timeout / 2
	if interval > 30*time.Second {
		interval = 30 * time.Second
	}
	if interval < time.Second && timeout > 0 {
		interval = timeout
	}
	m.startIdleReaper(timeout, interval)
}

func (m *Manager) startIdleReaper(timeout, checkInterval time.Duration) {
	m.stopIdleReaper()

	m.mu.Lock()
	m.idleTimeout = timeout
	if timeout <= 0 {
		m.mu.Unlock()
		return
	}
	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	m.reaperStop = stopCh
	m.reaperDone = doneCh
	m.mu.Unlock()

	go func() {
		defer close(doneCh)
		ticker := time.NewTicker(checkInterval)
		defer ticker.Stop()

		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				m.unloadIdleModels(timeout)
			}
		}
	}()
}

func (m *Manager) stopIdleReaper() {
	m.mu.Lock()
	stopCh := m.reaperStop
	doneCh := m.reaperDone
	m.reaperStop = nil
	m.reaperDone = nil
	m.mu.Unlock()

	if stopCh != nil {
		close(stopCh)
		<-doneCh
	}
}

func (m *Manager) unloadIdleModels(timeout time.Duration) {
	now := time.Now()
	type evictItem struct {
		name     string
		embedder Embedder
		idleFor  time.Duration
	}
	var toClose []evictItem

	m.mu.Lock()
	for name, entry := range m.models {
		idleFor := now.Sub(entry.lastUsed)
		if entry.inFlight == 0 && idleFor >= timeout {
			toClose = append(toClose, evictItem{
				name:     name,
				embedder: entry.embedder,
				idleFor:  idleFor,
			})
			delete(m.models, name)
		}
	}
	m.mu.Unlock()

	for _, item := range toClose {
		if err := item.embedder.Close(); err != nil {
			slog.Warn("Failed to close idle model", "model", item.name, "error", err)
		} else {
			slog.Info("Unloaded idle model", "model", item.name, "idle_for", item.idleFor.Round(time.Second).String())
		}
	}
}

func (m *Manager) SetGPU(useGPU bool, ep string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.useGPU = useGPU
	m.gpuEP = strings.ToLower(ep)
}

func (m *Manager) SetLRUCache(size int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if size > 0 {
		m.lruCache = NewLRUCache(size)
	} else {
		m.lruCache = nil
	}
}

func (m *Manager) SetModelConfig(name, filename string, dim int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.configFiles[name] = filename
	m.configDims[name] = dim
}

func (m *Manager) AddAlias(primary, alias string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.aliases[alias] = primary
}

func (m *Manager) SetPoolingConfig(name, pooling string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.poolingConfigs[name] = pooling
}

func (m *Manager) SetOnnxOptions(intra, inter int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onnxIntraThreads = intra
	m.onnxInterThreads = inter
}

func (m *Manager) resolveName(name string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if primary, ok := m.aliases[name]; ok {
		return primary
	}
	return name
}

func (m *Manager) GetEmbedder(requestedName string) (Embedder, error) {
	entry, err := m.acquireModel(requestedName, false)
	if err != nil {
		return nil, err
	}
	return entry.embedder, nil
}

// acquireModel returns the loadedModel for requestedName, loading it if needed.
// When trackInFlight is true, entry.inFlight is incremented and the caller MUST
// call releaseModel(entry) when finished.
func (m *Manager) acquireModel(requestedName string, trackInFlight bool) (*loadedModel, error) {
	name := m.resolveName(requestedName)

	m.mu.Lock()
	if entry, ok := m.models[name]; ok {
		entry.lastUsed = time.Now()
		if trackInFlight {
			entry.inFlight++
		}
		m.mu.Unlock()
		return entry, nil
	}

	intra := m.onnxIntraThreads
	inter := m.onnxInterThreads
	useGPU := m.useGPU
	gpuEP := m.gpuEP
	customFile := m.configFiles[name]
	dim := m.configDims[name]
	pooling := m.poolingConfigs[name]

	// Map name to folder
	var path string
	var possibleFolders []string

	if name == "multilingual-e5-small" {
		possibleFolders = append(possibleFolders, "fast-multilingual-e5-small", "models--qdrant--multilingual-e5-small")
	} else if name == "BAAI/bge-small-en-v1.5" {
		possibleFolders = append(possibleFolders, "fast-bge-small-en-v1.5", "models--BAAI--bge-small-en-v1.5")
	}

	folderName := "models--" + strings.ReplaceAll(name, "/", "--")
	if !strings.Contains(name, "/") {
		folderName = "models--qdrant--" + name
	}
	possibleFolders = append(possibleFolders, folderName)

	for _, f := range possibleFolders {
		testPath := filepath.Join(m.cacheDir, f)
		if _, err := os.Stat(testPath); err == nil {
			path = testPath
			break
		}
	}

	if path == "" {
		m.mu.Unlock()
		return nil, fmt.Errorf("model folder not found for %s in %s (tried %v)", name, m.cacheDir, possibleFolders)
	}

	if dim == 0 {
		dim = 384 // Fallback
	}

	onnxFile := "model.onnx"
	if customFile != "" {
		onnxFile = customFile
	}

	fullOnnxPath := filepath.Join(path, onnxFile)
	// Preloader always flattens downloads to the model dir root (filepath.Base),
	// so prefer the basename when it exists and the relative path was not kept.
	baseOnnxPath := filepath.Join(path, filepath.Base(onnxFile))
	if _, err := os.Stat(baseOnnxPath); err == nil {
		fullOnnxPath = baseOnnxPath
	}

	newEmb, err := NewCustomEmbedderWithFile(path, fullOnnxPath, dim, intra, inter, useGPU, gpuEP)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}

	if pooling != "" {
		newEmb.SetPooling(pooling)
	}

	entry := &loadedModel{
		embedder: newEmb,
		lastUsed: time.Now(),
	}
	if trackInFlight {
		entry.inFlight = 1
	}
	m.models[name] = entry
	m.mu.Unlock()
	return entry, nil
}

func (m *Manager) releaseModel(entry *loadedModel) {
	m.mu.Lock()
	entry.inFlight--
	entry.lastUsed = time.Now()
	m.mu.Unlock()
}

func NewCustomEmbedderWithFile(modelPath, onnxPath string, dim int, intraThreads, interThreads int, useGPU bool, gpuEP string) (*CustomEmbedder, error) {
	// 1. Load Tokenizer
	tk, err := NewTokenizer(filepath.Join(modelPath, "tokenizer.json"))
	if err != nil {
		return nil, fmt.Errorf("failed to load tokenizer at %s: %w", modelPath, err)
	}

	maxLen := 512

	// 2. Initialize ONNX Environment
	if !ort.IsInitialized() {
		rtPath := findOnnxRuntime()
		if rtPath != "" {
			ort.SetSharedLibraryPath(rtPath)
		}
		if err := ort.InitializeEnvironment(); err != nil {
			return nil, fmt.Errorf("failed to init ONNX: %w", err)
		}
	}

	// Session options
	options, err := ort.NewSessionOptions()
	if err != nil {
		return nil, fmt.Errorf("failed to create session options: %w", err)
	}
	defer options.Destroy()
	if intraThreads > 0 {
		options.SetIntraOpNumThreads(intraThreads)
	}
	if interThreads > 0 {
		options.SetInterOpNumThreads(interThreads)
	}

	// GPU Acceleration
	if useGPU {
		ep := gpuEP
		if ep == "" {
			// Auto-detect based on platform
			switch runtime.GOOS {
			case "darwin":
				ep = "coreml"
			case "windows":
				ep = "directml"
			default:
				ep = "cuda"
			}
		}

		switch ep {
		case "coreml":
			// 0 = default flags
			err = options.AppendExecutionProviderCoreML(0)
		case "cuda":
			// We can pass default CUDA options
			cudaOptions, _ := ort.NewCUDAProviderOptions()
			defer cudaOptions.Destroy()
			err = options.AppendExecutionProviderCUDA(cudaOptions)
		case "tensorrt":
			trtOptions, _ := ort.NewTensorRTProviderOptions()
			defer trtOptions.Destroy()
			err = options.AppendExecutionProviderTensorRT(trtOptions)
		case "directml":
			err = options.AppendExecutionProviderDirectML(0)
		default:
			err = fmt.Errorf("unsupported execution provider: %s", ep)
		}

		if err != nil {
			fmt.Printf("Warning: Failed to enable GPU acceleration (%s): %v. Falling back to CPU.\n", ep, err)
		} else {
			fmt.Printf("Enabled GPU acceleration using %s provider\n", ep)
		}
	}

	// 3. Dynamically inspect required ONNX graph inputs and outputs
	inputNames, outputName, isPooledOutput, err := detectGraphSignature(onnxPath)
	if err != nil {
		tk.Close()
		return nil, fmt.Errorf("failed to inspect ONNX graph for %s: %w", onnxPath, err)
	}

	// 4. Create Dynamic Session (runs with exact token length instead of padding to maxLen)
	session, err := ort.NewDynamicAdvancedSession(onnxPath, inputNames, []string{outputName}, options)
	if err != nil {
		tk.Close()
		return nil, fmt.Errorf("failed to create session for %s: %w", onnxPath, err)
	}

	return &CustomEmbedder{
		tokenizer:      tk,
		session:        session,
		inputNames:     inputNames,
		outputName:     outputName,
		isPooledOutput: isPooledOutput,
		dim:            dim,
		maxLen:         maxLen,
		pooling:        "mean", // Default
	}, nil
}

// detectGraphSignature queries ONNX Runtime for the model's declared graph inputs
// and outputs. Supported inputs are input_ids, attention_mask, token_type_ids
// (BERT-style), and position_ids (decoder/Qwen3-style). If the graph exposes a
// pre-pooled "sentence_embedding" output (e.g. EmbeddingGemma), it is preferred
// over "last_hidden_state".
func detectGraphSignature(onnxPath string) (inputNames []string, outputName string, isPooledOutput bool, err error) {
	inputInfos, outputInfos, err := ort.GetInputOutputInfo(onnxPath)
	if err != nil {
		return nil, "", false, err
	}

	inputNames = make([]string, 0, len(inputInfos))
	for _, info := range inputInfos {
		switch info.Name {
		case "input_ids", "attention_mask", "token_type_ids", "position_ids":
			inputNames = append(inputNames, info.Name)
		default:
			return nil, "", false, fmt.Errorf("unsupported ONNX input %q", info.Name)
		}
	}
	if len(inputNames) == 0 {
		return nil, "", false, fmt.Errorf("no inputs found in ONNX graph")
	}

	outputName = "last_hidden_state"
	for _, out := range outputInfos {
		if out.Name == "sentence_embedding" {
			outputName = "sentence_embedding"
			isPooledOutput = true
			break
		}
	}

	return inputNames, outputName, isPooledOutput, nil
}

func NewCustomEmbedder(modelPath string, dim int, intraThreads, interThreads int, useGPU bool, gpuEP string) (*CustomEmbedder, error) {
	return NewCustomEmbedderWithFile(modelPath, filepath.Join(modelPath, "model.onnx"), dim, intraThreads, interThreads, useGPU, gpuEP)
}

func (m *Manager) Embed(requestedName string, docs []string) ([][]float32, error) {
	name := m.resolveName(requestedName)

	results := make([][]float32, len(docs))
	var toEmbed []string
	var toEmbedIndices []int

	m.mu.RLock()
	cache := m.lruCache
	m.mu.RUnlock()

	for i, doc := range docs {
		if cache != nil {
			key := name + ":" + doc
			if val, ok := cache.Get(key); ok {
				results[i] = val
				continue
			}
		}
		toEmbed = append(toEmbed, doc)
		toEmbedIndices = append(toEmbedIndices, i)
	}

	if len(toEmbed) > 0 {
		entry, err := m.acquireModel(name, true)
		if err != nil {
			return nil, err
		}
		defer m.releaseModel(entry)

		embedded, err := entry.embedder.Embed(toEmbed)
		if err != nil {
			return nil, err
		}

		for i, val := range embedded {
			origIdx := toEmbedIndices[i]
			results[origIdx] = val
			if cache != nil {
				key := name + ":" + toEmbed[i]
				cache.Add(key, val)
			}
		}
	}

	return results, nil
}

func (m *Manager) Close() {
	m.stopIdleReaper()

	m.mu.Lock()
	toClose := make([]Embedder, 0, len(m.models))
	for _, entry := range m.models {
		toClose = append(toClose, entry.embedder)
	}
	m.models = make(map[string]*loadedModel)
	m.mu.Unlock()

	for _, emb := range toClose {
		emb.Close()
	}
}

func (m *Manager) GetActiveModels() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	active := make([]string, 0, len(m.models))
	for name := range m.models {
		active = append(active, name)
	}
	return active
}
