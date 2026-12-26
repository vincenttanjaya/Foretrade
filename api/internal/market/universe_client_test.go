package market

func testMarketClient(base string) *Client {
	c := NewClient(base)
	c.HyperliquidBase, c.PopdexBase = base, base
	if base == "" {
		c.HyperliquidBase, c.PopdexBase = "http://127.0.0.1:1", "http://127.0.0.1:1"
	}
	return c
}
