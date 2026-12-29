module github.com/mhdaslam790/kiln

go 1.23.2

require github.com/spf13/cobra v1.9.1

require (
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/spf13/pflag v1.0.6 // indirect
)

// v1.14.1 was tagged before its cache fix merged: it lacks the fix its
// release notes describe. Use v1.14.2.
retract v1.14.1
