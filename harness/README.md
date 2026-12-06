# Harness

Basic agentic harness, to learn more about how such things work, starting from
tutorial here: https://jeffbailey.us/blog/2026/11/17/how-do-i-build-an-agent-harness/

## Overview

      +-----------------------+
      |                       v
      |       +-------------------------------+
      |       |      You type a request       |
      |       +-------------------------------+
      |                       |
      |                       v
      |       +-------------------------------+
      |       |  Harness appends it to the    |
      |       |  history                      |
      |       +-------------------------------+
      |                       |
      |                       v
      |       +-------------------------------+
      |       |  Model reads the history and  |<------------------------+
      |       |  the tool list                |                         |
      |       +-------------------------------+                         |
      |                       |                                         |
      |                       v                                         |
      |             /-------------------\                               |
      |            <  Did the model ask  >  Yes   +-----------------+   |
      |            <  for a tool?        >------->| Harness runs    |   |
      |             \-------------------/         | the tool        |   |
      |                       |                   +-----------------+   |
      |                       | No                         |            |
      |                       v                            v            |
      |       +-------------------------------+   +-----------------+   |
      +-------|  Harness prints the answer    |   | Harness appends |   |
              +-------------------------------+   | the tool result |---+
                                                  | to the history  |
                                                  +-----------------+


## Install prerequisites

```bash
    # Install (and start) Ollama
    $ curl -fsSL https://ollama.com/install.sh | sh

    # Small and fast model for testing
    $ ollama pull gemma4:e4b

    # Confirm that Ollama's server is running and the model is listed
    $ curl http://localhost:11434/v1/models
    {"object":"list","data":[{"id":"gemma4:e4b","object":"model","created":1796167960,"owned_by":"library"}]}

```

## DRAFT Manual llama.cpp installation DRAFT

```bash
    # --- 1. Get the source ---------------------------------------------------------------------

    # Clone the official repository (the canonical docs are in docs/build.md)
    git clone https://github.com/ggml-org/llama.cpp.git
    cd llama.cpp

    # Optional: build a named release instead of master; this leaves HEAD detached at the tag
    git checkout v1.1.1

    # --- 2. Build (CPU only) -------------------------------------------------------------------

    # Configure: probe compilers and generate Unix Makefiles in ./build (Release is the default)
    cmake -B build

    # Build: --build <dir> must come first, then options in any order; -j 16 = 16 parallel jobs
    cmake --build build --config Release -j 16

    # --- 3. Benchmark --------------------------------------------------------------------------

    # Download the model on first use (cached in ~/.cache/huggingface/hub) and compare thread
    # counts; this repo has no Q4_K_M, so -hf fell back to Q8_0 (7.46 GiB)
    ./build/bin/llama-bench -hf ggml-org/gemma-4-E4B-it-GGUF -t 8,16,32

    # Ask for Q4_K_M explicitly from a repo that has it; 16 threads was the best setting above
    ./build/bin/llama-bench -hf bartowski/google_gemma-4-E4B-it-GGUF:Q4_K_M -t 16

    # --- 4. Optional: Vulkan build for the AMD GPU ---------------------------------------------

    # Install the Vulkan headers, shader compiler, diagnostics and the Mesa RADV driver
    sudo apt install libvulkan-dev glslc spirv-headers vulkan-tools mesa-vulkan-drivers

    # Check that the GPU is visible (look for something like "RADV NAVI10")
    vulkaninfo --summary

    # Configure and build into a separate directory, so ./build stays CPU-only for comparison
    cmake -B build-vulkan -DGGML_VULKAN=ON
    cmake --build build-vulkan -j 16

    # Confirm llama.cpp sees the GPU, then benchmark with all layers offloaded to it
    ./build-vulkan/bin/llama-bench --list-devices
    ./build-vulkan/bin/llama-bench -hf bartowski/google_gemma-4-E4B-it-GGUF:Q4_K_M -ngl 99

    # --- 5. Run the OpenAI-compatible server ---------------------------------------------------

    # Serve on 127.0.0.1:9931 (the default) under the API model name gemma4:e4b, with an
    # 8192-token context; for the Vulkan build use ./build-vulkan/bin/... and add -ngl 99
    ./build/bin/llama-server -hf bartowski/google_gemma-4-E4B-it-GGUF:Q4_K_M -t 16 \
      --alias gemma4:e4b -c 8192

    # --- 6. Check the server (from a second terminal) ------------------------------------------

    # Health check: needs no API key
    curl http://127.0.0.1:9931/health

    # List the models the API offers; should show the gemma4:e4b alias
    curl http://127.0.0.1:9931/v1/models

    # Send a chat request; the reply text is in choices[0].message.content
    curl http://127.0.0.1:9931/v1/chat/completions \
    -H 'Content-Type: application/json' \
    -d '{"model": "gemma4:e4b",
         "messages": [{"role": "user", "content": "Say hello in five words."}]}'

    # The built-in chat web UI is at http://127.0.0.1:9931 in a browser

    Notes:

    - Section 1 uses the HTTPS clone URL. Your own clone uses the SSH remote. Either works.
    - Section 3's Q4_K_M commands are ones I suggested, not ones you've run yet. Section 3
    also has your Q8_0 benchmark, the one you ran. The Vulkan section, the server and the
    curl checks in sections 4–6 are suggestions too. Run them in the order shown.
    - Section 6 assumes the server is running in another terminal. Start it with the command
    in section 5.
```
