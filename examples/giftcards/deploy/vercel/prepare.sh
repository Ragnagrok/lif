#!/usr/bin/env bash
# What is sent to Vercel, in deploy/out/vercel: the same image, that does it all in one process, and sleeps while nobody comes.
set -euo pipefail
cd "$(dirname "$0")/.."
mkdir -p out/vercel
cp vercel/vercel.json out/vercel/
sed 's/^CMD .*/CMD ["all", "8080"]/' Dockerfile >out/vercel/Dockerfile.vercel
rm -rf out/vercel/out
mkdir out/vercel/out
cp -r out/server out/web out/vercel/out/
