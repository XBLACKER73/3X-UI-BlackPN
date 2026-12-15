// Effective per-direction speed caps in Mbps for forms and info views.
// Mirrors model.EffectiveSpeedLimits on the backend: when both separate caps
// are zero the legacy symmetric speedLimitMbps applies to both directions.
// Zero means unlimited.
export function effectiveSpeedLimits(
  legacyMbps?: number | null,
  upMbps?: number | null,
  downMbps?: number | null,
): { upMbps: number; downMbps: number } {
  const up = Math.max(0, Number(upMbps) || 0);
  const down = Math.max(0, Number(downMbps) || 0);
  if (up === 0 && down === 0) {
    const legacy = Math.max(0, Number(legacyMbps) || 0);
    return { upMbps: legacy, downMbps: legacy };
  }
  return { upMbps: up, downMbps: down };
}
