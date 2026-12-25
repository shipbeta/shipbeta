# Test containers use their own names and ports, and listen on this machine only.
PG := shipbeta-test-pg
S3 := shipbeta-test-s3
export SHIPBETA_TEST_DATABASE_URL ?= postgres://postgres:test@127.0.0.1:15432/shipbeta?sslmode=disable
S3_ENV := SHIPBETA_TEST_S3_ENDPOINT=http://127.0.0.1:18333 SHIPBETA_TEST_S3_BUCKET=shipbeta SHIPBETA_TEST_S3_REGION=us-east-1 \
          SHIPBETA_TEST_S3_ACCESS_KEY=testkey SHIPBETA_TEST_S3_SECRET_KEY=testsecret

.PHONY: build generate lint test test-local test-s3 test-r2 fuzz services services-stop
build:
	go build -o bin/shipbeta ./cmd/server
generate:
	docker run --rm -v "$(CURDIR)":/src -w /src sqlc/sqlc:1.31.1 generate
lint:
	@test -z "$$(gofmt -l cmd internal)" || { gofmt -l cmd internal; exit 1; }
	go vet ./...

# Use "make -j test" to run both suites at once.
test: test-local test-s3
test-local: services
	go test -race ./...
test-s3: services
	$(S3_ENV) go test -race ./internal/storage ./internal/server

# Checks presigned multipart uploads on a real bucket. Set SHIPBETA_TEST_S3_* first.
test-r2:
	@test -n "$$SHIPBETA_TEST_S3_BUCKET" || { echo "Set SHIPBETA_TEST_S3_ENDPOINT, _BUCKET, _ACCESS_KEY and _SECRET_KEY"; exit 1; }
	go test -count=1 -v -run TestS3 ./internal/storage

# Without a cap, minimizing can use up the whole run and test almost nothing.
fuzz:
	go test ./internal/parser -run xxx -fuzz FuzzParse -fuzztime 30s -fuzzminimizetime 1x
	go test ./internal/parser -run xxx -fuzz FuzzDecodeImage -fuzztime 30s -fuzzminimizetime 1x

services:
	@docker inspect $(PG) >/dev/null 2>&1 || docker run -d --rm --name $(PG) -p 127.0.0.1:15432:5432 \
	  -e POSTGRES_PASSWORD=test -e POSTGRES_DB=shipbeta postgres:18-alpine >/dev/null
	@docker inspect $(S3) >/dev/null 2>&1 || docker run -d --rm --name $(S3) -p 127.0.0.1:18333:8333 \
	  -e AWS_ACCESS_KEY_ID=testkey -e AWS_SECRET_ACCESS_KEY=testsecret \
	  chrislusf/seaweedfs:latest server -s3 -dir=/data >/dev/null
	@for i in $$(seq 60); do docker exec $(PG) pg_isready -q -h 127.0.0.1 -U postgres && exit 0; sleep 0.5; done; \
	  echo "Postgres did not start"; exit 1
	@for i in $$(seq 60); do echo "s3.bucket.create -name shipbeta" | docker exec -i $(S3) weed shell >/dev/null 2>&1; \
	  echo "s3.bucket.list" | docker exec -i $(S3) weed shell 2>/dev/null | grep -q shipbeta && exit 0; sleep 1; done; \
	  echo "S3 test server did not start"; exit 1
services-stop:
	-docker stop $(PG) $(S3)
