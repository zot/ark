# CRC: crc-CLI.md | R4018
.PHONY: build clean watch FORCE

# R4018: each dist/ bundle is a file target, rebuilt only when an input it read
# last time changed. esbuild's metafile lists those inputs; esbuild-deps.js turns
# it into .deps/NAME.d (outside dist/, so the cache never ships it). With no
# .d yet, FORCE rebuilds, since nothing records what the bundle read.
build: dist/pdf-chunk-element.js dist/pdf-chunk-element.worker.js
FORCE:

dist/pdf-chunk-element.js: node_modules $(if $(wildcard .deps/pdf-chunk-element.d),,FORCE)
	@mkdir -p .deps
	npx esbuild src/pdf-chunk-element.ts --outfile=$@ --bundle --format=esm --sourcemap --metafile=.deps/pdf-chunk-element.json
	node ../scripts/esbuild-deps.js .deps/pdf-chunk-element.json $@ > .deps/pdf-chunk-element.d.tmp && mv .deps/pdf-chunk-element.d.tmp .deps/pdf-chunk-element.d

-include .deps/pdf-chunk-element.d

# The pdfjs worker's only input is under node_modules/, so the install stamp is its dependency.
dist/pdf-chunk-element.worker.js: node_modules
	npx esbuild node_modules/pdfjs-dist/build/pdf.worker.mjs --bundle --outfile=$@ --format=esm --sourcemap

watch: node_modules
	npx esbuild src/pdf-chunk-element.ts --bundle --outfile=dist/pdf-chunk-element.js --format=esm --sourcemap --watch

node_modules: package.json
	npm install
	@touch node_modules

clean:
	rm -rf dist node_modules .deps
