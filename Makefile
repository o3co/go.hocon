TESTDATA_REPO  := o3co/xx.hocon
TESTDATA_REF   := main

# xx.hocon is the only source of the conformance fixtures: nothing below is
# committed here, and `make testdata` replaces each directory whole.
#   xx testdata/hocon/             -> testdata/hocon/
#   xx expected/hocon/             -> testdata/expected/
#   xx testdata/emitter-roundtrip/ -> testdata/emitter-roundtrip/
#   xx testdata/format-ingestion/  -> adapters/testdata-format-ingestion/
#   xx testdata/model-corpora/     -> testdata/model-corpora/
# Each entry is <xx source dir>:<local dir>. Inputs of go.hocon's own tests
# live in testdata/local/, which is committed and never replaced.
FETCHED := testdata/hocon:testdata/hocon \
           expected/hocon:testdata/expected \
           testdata/emitter-roundtrip:testdata/emitter-roundtrip \
           testdata/format-ingestion:adapters/testdata-format-ingestion \
           testdata/model-corpora:testdata/model-corpora

.PHONY: testdata test test-adapters test-all

# The commit is read with `git ls-remote` (no REST API rate limit), or taken
# from `make testdata XX_HOCON_SHA=<commit>` (CI passes the commit its cache
# key names), and that commit's archive is downloaded, so .xx-hocon-version
# always names the content on disk. Nothing is replaced until the archive is
# extracted and holds every source directory, and the version file is removed
# first: a fetch stopped halfway fetches again next time.
# Exported, so the recipe reads it from the environment as data rather than
# having make paste it into the shell text.
XX_HOCON_SHA ?=
export XX_HOCON_SHA

testdata:
	@set -e; \
	remote_sha="$$XX_HOCON_SHA"; source="XX_HOCON_SHA"; \
	if [ -z "$$remote_sha" ]; then \
	  source="git ls-remote of $(TESTDATA_REPO) $(TESTDATA_REF)"; \
	  remote_sha=$$(git ls-remote "https://github.com/$(TESTDATA_REPO).git" "refs/heads/$(TESTDATA_REF)" | cut -f1); \
	fi; \
	case "$$remote_sha" in \
	  *[!0-9a-f]*|"") echo "$$source gave '$$remote_sha', not a commit sha" >&2; exit 1 ;; \
	esac; \
	[ $${#remote_sha} -eq 40 ] || { echo "$$source gave '$$remote_sha', not a full commit sha" >&2; exit 1; }; \
	present=1; \
	for pair in $(FETCHED); do [ -d "$${pair#*:}" ] || present=0; done; \
	if [ $$present = 1 ] && [ -f .xx-hocon-version ] && [ "$$(cat .xx-hocon-version)" = "$$remote_sha" ]; then \
	  echo "Test data up to date ($$remote_sha)"; exit 0; \
	fi; \
	tmpdir="$$(mktemp -d)"; \
	trap 'rm -rf "$$tmpdir"' EXIT; \
	trap 'exit 1' INT TERM; \
	curl -sSfL "https://github.com/$(TESTDATA_REPO)/archive/$$remote_sha.tar.gz" -o "$$tmpdir/archive.tar.gz"; \
	tar xzf "$$tmpdir/archive.tar.gz" -C "$$tmpdir" --strip-components=1; \
	for pair in $(FETCHED); do \
	  src="$${pair%%:*}"; dst="$${pair#*:}"; \
	  case "$$dst" in \
	    testdata/local|testdata/local/*) echo "refusing to replace $$dst" >&2; exit 1 ;; \
	    testdata/?*|adapters/testdata-?*) ;; \
	    *) echo "refusing to replace $$dst" >&2; exit 1 ;; \
	  esac; \
	  [ -d "$$tmpdir/$$src" ] || { echo "$(TESTDATA_REPO) has no $$src" >&2; exit 1; }; \
	done; \
	rm -f .xx-hocon-version; \
	for pair in $(FETCHED); do \
	  src="$${pair%%:*}"; dst="$${pair#*:}"; \
	  rm -rf "./$$dst"; \
	  mkdir -p "$$dst"; \
	  cp -R "$$tmpdir/$$src/." "$$dst/"; \
	done; \
	echo "$$remote_sha" > .xx-hocon-version; \
	echo "Done. Fetched $$remote_sha"

test:
	go test ./... -count=1

# The adapters/ directory is a module of its own, so the root module's ./...
# stops at its boundary and it needs a target of its own.
test-adapters:
	$(MAKE) -C adapters test

test-all: test test-adapters
