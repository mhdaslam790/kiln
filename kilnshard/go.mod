module github.com/mhdaslam790/kiln/kilnshard

go 1.23.2

require github.com/mhdaslam790/kiln v1.14.0

replace github.com/mhdaslam790/kiln => ../

// v0.2.0 and v0.2.1 call orm.CacheSpace but require kiln v1.8.0, so they
// fail to build unless the app already requires kiln v1.14.0 or later.
retract [v0.2.0, v0.2.1]
