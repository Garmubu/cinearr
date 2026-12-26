// Package webview2 shows a page in a window of ours with WebView2, the web
// engine Microsoft provides for the applications of Windows, and installs
// it when it is missing.
//
// It talks to the component installed on the computer through COM, without
// cgo nor WebView2Loader.dll: finding it and starting it is what
// OpenWebView2Loader and go-webview2 worked out (see CREDITS.md). The order
// of the methods comes from WebView2.idl; Microsoft never changes it.
//
// Everything here is for Windows; the other systems have an empty package.
package webview2
