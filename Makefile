# The Go build lives in runtime/; every target is forwarded there.
all:
	$(MAKE) -C runtime

.DEFAULT:
	$(MAKE) -C runtime $@
