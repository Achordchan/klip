//go:build !darwin

package update

import "errors"

var errNoBundles = errors.New("application bundles are a macOS thing")

func unpackBundle(string, string) error         { return errNoBundles }
func copyTree(string, string) error             { return errNoBundles }
func plistValue(string, string) (string, error) { return "", errNoBundles }
func verifySignature(string) error              { return errNoBundles }
func swapPaths(string, string) error            { return errNoBundles }
func openApp(string) error                      { return errNoBundles }
func stopApp(string) error                      { return errNoBundles }
func canRenameIn(string, string) bool           { return false }
func swapsAtomically(string) bool               { return false }
func macAlert(string, string)                   {}
