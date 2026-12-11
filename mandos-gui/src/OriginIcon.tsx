// Where a client comes from, as an icon in the sidebar (Material Symbols Rounded):
// team file = filled cloud, only on this Mac = outlined laptop — the strongest contrast,
// so the local exceptions stand out. The client page still says it in words.

const CLOUD_FILLED =
  "M251-160q-88 0-149.5-61.5T40-371q0-78 50-137t127-71q20-97 94-158.5T482-799q112 0 189 81.5T748-522v24q72-2 122 46.5T920-329q0 69-50 119t-119 50H251Z";
const LAPTOP_MAC =
  "M57-160q-23.51 0-40.26-17.63Q0-195.25 0-220h141q-24 0-42-18t-18-42v-500q0-24 18-42t42-18h678q24 0 42 18t18 42v500q0 24-18 42t-42 18h141q0 25-17.62 42.5Q924.75-160 900-160H57Zm447-32q10-10 10-24t-10-24q-10-10-24-10t-24 10q-10 10-10 24t10 24q10 10 24 10t24-10Zm-363-88h678v-500H141v500Zm0 0v-500 500Z";

export default function OriginIcon({ team, size = 17 }: { team: boolean; size?: number }) {
  const label = team ? "Aus dem Team" : "Nur auf diesem Mac";
  return (
    <svg width={size} height={size} viewBox="0 -960 960 960" fill="currentColor" role="img" aria-label={label}>
      <title>{label}</title>
      <path d={team ? CLOUD_FILLED : LAPTOP_MAC} />
    </svg>
  );
}
