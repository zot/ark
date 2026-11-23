# CRC: crc-CLI.md | R4018
.PHONY: build test clean watch FORCE

# R4018: each dist/ bundle is a file target, rebuilt only when an input it read
# last time changed. esbuild's metafile lists those inputs; esbuild-deps.js turns
# it into .deps/NAME.d (outside dist/, so the cache never ships it). With no
# .d yet, FORCE rebuilds, since nothing records what the bundle read.
build: dist/ark-markdown-editor.js
FORCE:

dist/ark-markdown-editor.js: node_modules $(if $(wildcard .deps/ark-markdown-editor.d),,FORCE)
	@mkdir -p .deps
	npx esbuild src/index.ts --outfile=$@ --bundle --format=esm --sourcemap --metafile=.deps/ark-markdown-editor.json
	node ../scripts/esbuild-deps.js .deps/ark-markdown-editor.json $@ > .deps/ark-markdown-editor.d.tmp && mv .deps/ark-markdown-editor.d.tmp .deps/ark-markdown-editor.d

-include .deps/ark-markdown-editor.d

test: node_modules
	node --test src/appearance.test.ts

watch: node_modules
	npx esbuild src/index.ts --bundle --outfile=dist/ark-markdown-editor.js --format=esm --sourcemap --watch

node_modules: package.json
	npm install
	@touch node_modules

clean:
	rm -rf dist node_modules .deps
