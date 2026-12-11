//go:generate go run github.com/golang/mock/mockgen@v1.6.0 -package mocks -destination MockSPIBus.go github.com/hatstand/shinywaffle/hwio SPIBus
//go:generate go run github.com/golang/mock/mockgen@v1.6.0 -package mocks -destination MockPin.go github.com/hatstand/shinywaffle/hwio Pin

package mocks
