#!/bin/sh
# Starts GoPanel with DeepSeek Harness as its chat and LM Studio as the model.
# Needs Node (see dsh's own requirements) and LM Studio's server on port 1234.
cd "$(dirname "$0")/../.." && mkdir -p workspace && make -s && exec ./gopanel \
  -home https://gocoder.io/app/ \
  -site gocoder=https://gocoder.io/app/ \
  -site gocoder.io=https://gocoder.io/app/ \
  -site cocoder=https://gocoder.io/app/ \
  -site cocoder.io=https://gocoder.io/app/ \
  -dir workspace \
  -model http://127.0.0.1:1234 \
  -start "LMSTUDIO_API_KEY=lm-studio exec npx -y @deepseek-ai/dsh@0.3.0-rc.2 web --patch ../examples/dsh-lmstudio/panel.cordis.yml --no-open"
