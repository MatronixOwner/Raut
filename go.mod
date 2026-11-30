module github.com/MatronixOwner/Raut

go 1.26.0

require (
	github.com/gorilla/websocket v1.5.3
	github.com/jchv/go-webview2 v0.0.0-20260205173254-56598839c808
	github.com/ncruces/go-sqlite3 v0.38.1
	golang.org/x/sys v0.50.0
)

require (
	github.com/jchv/go-winloader v0.0.0-20250406163304-c1995be93bd1 // indirect
	github.com/ncruces/go-sqlite3-wasm/v6 v6.7.35401 // indirect
	github.com/ncruces/julianday v1.0.0 // indirect
)

// Все зависимости тянутся напрямую с github.com (без proxy.golang.org и sum.golang.org,
// которые могут быть недоступны в РФ). Официальные зеркала golang.org/x/* на GitHub:
replace (
	golang.org/x/crypto => github.com/golang/crypto v0.59.0
	golang.org/x/sync => github.com/golang/sync v0.25.0
	golang.org/x/sys => github.com/golang/sys v0.50.0
	golang.org/x/text => github.com/golang/text v0.44.0
	golang.org/x/tools => github.com/golang/tools v0.52.0
	lukechampine.com/adiantum => github.com/lukechampine/adiantum v1.1.1
)
