# CRC: crc-ArkSearchElement.md | R4016, R4017, R4018
.PHONY: build test clean watch FORCE

# R4018: each dist/ bundle is a file target, rebuilt only when an input it read
# last time changed. esbuild's metafile lists those inputs; esbuild-deps.js turns
# it into .deps/NAME.d (outside dist/, so the cache never ships it). With no
# .d yet, FORCE rebuilds, since nothing records what the bundle read.
build: dist/ark-search-element.js dist/ark-search-element.css
FORCE:

dist/ark-search-element.js: node_modules $(if $(wildcard .deps/ark-search-element.d),,FORCE)
	@mkdir -p .deps
	npx esbuild src/ark-search-element.ts --outfile=$@ --bundle --format=esm --sourcemap --metafile=.deps/ark-search-element.json
	node ../scripts/esbuild-deps.js .deps/ark-search-element.json $@ > .deps/ark-search-element.d.tmp && mv .deps/ark-search-element.d.tmp .deps/ark-search-element.d

-include .deps/ark-search-element.d

# R4017: the stylesheet is tracked source in src/; dist/ is build output.
dist/ark-search-element.css: src/ark-search-element.css
	@mkdir -p dist
	cp $< $@

test: node_modules
	node --test src/mode-menu.test.ts src/link-batch.test.ts src/filter-polarity.test.ts

watch: node_modules
	npx esbuild src/ark-search-element.ts --bundle --outfile=dist/ark-search-element.js --format=esm --sourcemap --watch

node_modules: package.json
	npm install
	@touch node_modules

clean:
	rm -rf dist node_modules .deps
