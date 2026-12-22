/** cvss writes a CVSS score with its one decimal: CVSS 7.0. */
export const cvss = (score: number) => "CVSS " + score.toFixed(1);
