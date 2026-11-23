# CRC: crc-CLI.md | R4018
.PHONY: build clean watch FORCE

# R4018: each dist/ bundle is a file target, rebuilt only when an input it read
# last time changed. esbuild's metafile lists those inputs; esbuild-deps.js turns
# it into .deps/NAME.d (outside dist/, so the cache never ships it). With no
# .d yet, FORCE rebuilds, since nothing records what the bundle read.
build: dist/tag-overview.js
FORCE:

dist/tag-overview.js: node_modules $(if $(wildcard .deps/tag-overview.d),,FORCE)
	@mkdir -p .deps
	npx esbuild src/tag-overview.ts --outfile=$@ --bundle --format=esm --sourcemap --metafile=.deps/tag-overview.json
	node ../scripts/esbuild-deps.js .deps/tag-overview.json $@ > .deps/tag-overview.d.tmp && mv .deps/tag-overview.d.tmp .deps/tag-overview.d

-include .deps/tag-overview.d

watch: node_modules
	npx esbuild src/tag-overview.ts --bundle --outfile=dist/tag-overview.js --format=esm --sourcemap --watch

node_modules: package.json
	npm install
	@touch node_modules

clean:
	rm -rf dist node_modules .deps
