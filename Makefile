.PHONY: test vet

# Integration tests start PostgreSQL in Docker via Testcontainers,
# or use TEST_DATABASE_URL if it is set.
test:
	go test -race ./...

vet:
	go vet ./...
