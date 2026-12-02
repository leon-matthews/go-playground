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
