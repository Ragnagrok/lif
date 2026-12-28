module example.com/giftcards

go 1.27.0

require (
	github.com/Ragnagrok/lif v0.0.0
	github.com/Ragnagrok/vef v0.0.0
)

replace (
	github.com/Ragnagrok/lif => ../..
	github.com/Ragnagrok/vef => ../../../vef
)
