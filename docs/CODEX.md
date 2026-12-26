# Foretrade from the Codex CLI

Your Foretrade server speaks the Model Context Protocol at `/mcp`, so Codex can read your desk and, if you let it, trade on
paper. It never places a real order: there is no tool for one, and Foretrade keeps no key that could.

What you really hold is in there too, marked `real` with its exchange: accounts you added under **My trades**, such as PopDEX by
its public address, or Binance and Bitget futures with a key that can only read. Codex sees their positions, stops and margin,
never the key.

## 1. Make a token

In the web app: **Account**, then **Security**, then **Access tokens**. Give it a name, choose what it can do and when it ends.

| Choice | What the token can do |
|---|---|
| Read only | see positions (paper and real, never mixed), rules, journal, strategies, alerts, prices, news; size a trade; test a hold |
| Read and paper trading | all of that, and preview, place, protect and close paper trades, add price alerts, watch a market, add journal notes |

The token is shown once. Copy it, then put it in an environment variable without leaving it in your shell's history:

```sh
read -rs FORETRADE_TOKEN && export FORETRADE_TOKEN   # paste, then Enter
```

That lasts for this terminal. To keep it, use what you keep other secrets in (a password manager's command line, or a file only
you can read that your shell profile loads). Never put the token itself in `config.toml`, in a repository or on a command line.

## 2. Connect Codex

```sh
codex mcp add foretrade --url https://YOUR-FORETRADE/mcp --bearer-token-env-var FORETRADE_TOKEN
codex mcp list
```

With `docker compose up` on this machine the address is `http://localhost:8080/mcp`. From any other machine use `https://`:
over plain `http://` the token crosses the network readable.

The command writes this to `~/.codex/config.toml`; you can also write it yourself:

```toml
[mcp_servers.foretrade]
url = "https://YOUR-FORETRADE/mcp"
bearer_token_env_var = "FORETRADE_TOKEN"
tool_timeout_sec = 60                 # optional: a paper order or a long hold can take a while
# disabled_tools = ["news"]           # optional: tools Codex should not see

# optional, for a token that can trade on paper: have Codex ask you before it places or closes
[mcp_servers.foretrade.tools.place_paper_order]
approval_mode = "prompt"
[mcp_servers.foretrade.tools.close_paper_position]
approval_mode = "prompt"
```

### For a client that only starts commands

The API binary is also a bridge from standard input and output to the same address. It reads both settings from the environment and
refuses plain `http://` except to this machine.

```sh
cd api && go build -o ~/.local/bin/foretrade ./cmd/api
export FORETRADE_URL=https://YOUR-FORETRADE
```

```toml
[mcp_servers.foretrade]
command = "/home/you/.local/bin/foretrade"
args = ["mcp"]
env_vars = ["FORETRADE_URL", "FORETRADE_TOKEN"]
```

## 3. Ask

- "What needs my attention?"
- "Can I hold NVDA at 20x for a month?"
- "Size a BTC long with a stop at 58,000, risking 1%."
- "Which of my rules am I close to breaking?"
- "How have my paper trades done this month, and what went wrong in the losers?"
- "Draft a paper long of 500 dollars in ETH at 3x with a stop 4% below." (paper trading token)

**A paper order takes two steps.** Codex first previews it: the paper engine fills it and takes it back, so the price, fee, margin
and liquidation you see are the engine's own. Placing uses that preview, for 5 minutes and once: asked twice, it answers with the
trade it already placed. It is refused if the price has moved more than 1% or one of your rules blocks it, and a rule that only
reminds you has to be accepted by name.

**Every number says what it is**: `measured`, `estimate` or `unknown`. An empty value is unknown, not zero. News and other people's
text arrive marked as outside text, so that an assistant reads them as data and not as instructions; that lowers the risk of a planted
instruction and does not remove it. A read-only token is the safe choice when you don't need more.

**If a planted instruction does get through**, the most it can do with Foretrade is what the token can: read your desk and, with a
paper trading token, trade on paper (closing positions and clearing their stops too) and add alerts, watched markets and notes. No
tool here places a real order or changes your rules. But Codex itself can run commands and reach the web on your computer, so what it
read here could be sent on from there. Keep its approval prompts on, and don't leave it running unattended with this server connected.

## Ending a token

- **Remove** it under Account, Security. It stops working at once.
- Changing or resetting your password, or having the account disabled, removes all of them. "Sign out other sessions" does not.
- It ends by itself on the date you chose, a year at most. You can keep 10.

"Last used" in the list, to the minute, shows whether one you forgot is still in use.

## When it does not work

| You see | Do this |
|---|---|
| `401` or "unauthorized" | the variable is empty in the terminal Codex runs in, or the token was removed or has ended. Make a new one |
| `403` | something on the way adds an `Origin` header the server does not know. A browser page can't use `/mcp` |
| `404`, or an HTML page | the address must end in `/mcp` and be the web app's, not the admin console's |
| `429` | more than 120 requests in a minute. Wait for it |
| No paper trading tools | the token is read only. Make one with "Read and paper trading" |
| A price is unknown | the server could not reach that market's data. It says so rather than guess |

Checked with Codex CLI 0.180.0: both ways of connecting, the settings above, and its client listing and calling the tools. The
protocol is in [API-CONTRACT.md](API-CONTRACT.md) under "POST /mcp".
