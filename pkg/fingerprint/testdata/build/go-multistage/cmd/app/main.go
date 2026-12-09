package main

import "example.test/app/internal/greet"

var version = "dev"

func main() { greet.Print(version) }
