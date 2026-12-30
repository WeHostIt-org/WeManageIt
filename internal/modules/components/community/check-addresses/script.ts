// Checks addresses side by side and returns a table of the results.
export async function main(addresses: string[], seconds = 10, failWhenDown = true) {
  const rows = await Promise.all(
    addresses.map(async (address) => {
      const started = performance.now();
      try {
        const res = await fetch(address, {
          redirect: "follow",
          signal: AbortSignal.timeout(seconds * 1000),
        });
        await res.body?.cancel();
        return { address, up: res.ok, status: String(res.status), ms: Math.round(performance.now() - started) };
      } catch (e) {
        return { address, up: false, status: (e as Error).message, ms: Math.round(performance.now() - started) };
      }
    }),
  );
  const down = rows.filter((r) => !r.up);
  for (const r of rows) console.log(`${r.up ? "up  " : "down"} ${r.address} ${r.status} ${r.ms} ms`);
  if (failWhenDown && down.length > 0) {
    throw new Error(`${down.length} of ${rows.length} are down: ${down.map((r) => r.address).join(", ")}`);
  }
  return rows;
}
