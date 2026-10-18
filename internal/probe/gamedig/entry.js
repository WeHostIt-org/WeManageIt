// Reads {type, host, port, givenPortOnly} as JSON on stdin and writes one
// JSON line: {name, map, players, maxplayers, ping} or {error}.
import { GameDig } from 'gamedig'

function reason (e) {
  const lines = String((e && e.stack) || e).split('\n')
  let last = ''
  for (let i = 0; i < lines.length; i++) {
    if (lines[i].startsWith('Attempt #') && i + 1 < lines.length) last = lines[i + 1]
  }
  return (last || String((e && e.message) || e)).replace(/^\w*Error:\s*/, '').trim()
}

let out
try {
  const input = JSON.parse(await new Response(Deno.stdin.readable).text())
  const opts = { type: input.type, host: input.host, givenPortOnly: !!input.givenPortOnly, maxRetries: 1, attemptTimeout: input.timeoutMs || 10000 }
  if (input.port) opts.port = input.port
  const r = await GameDig.query(opts)
  out = {
    name: r.name || '',
    map: r.map || '',
    players: typeof r.numplayers === 'number' ? r.numplayers : (r.players ? r.players.length : 0),
    maxplayers: r.maxplayers || 0,
    ping: r.ping || 0
  }
} catch (e) {
  out = { error: reason(e) }
}
console.log(JSON.stringify(out))
Deno.exit(0)
