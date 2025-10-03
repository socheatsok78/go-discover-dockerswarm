tidy:
	go mod tidy
build:
	@$(MAKE) -C cmd clean build
clean:
	@$(MAKE) -C cmd clean
