/** Design system 0.15.1 fills `RankedBars` in airmail on a track at least 120px wide; drop this once a release draws them neutral on a narrower track. */
export const RANKED_NEUTRAL =
  "max-[600px]:grid-cols-[minmax(72px,max-content)_minmax(48px,1fr)_auto_auto]! [&_.af-row-share-fill]:bg-(--af-color-control-border)!";

/** Design system 0.15.1 keeps `DefinitionBar` on one line, which a phone cuts; drop this once a release puts two items to a row under 600px. */
export const DEFINITION_STACK =
  "max-[599px]:grid! max-[599px]:w-full! max-[599px]:grid-cols-2 max-[599px]:[&>button]:min-w-0! max-[599px]:[&>button:nth-of-type(2n)]:border-r-0! max-[599px]:[&>button:nth-of-type(n+3)]:border-t max-[599px]:[&>button:nth-of-type(n+3)]:border-t-(--af-color-line)";
