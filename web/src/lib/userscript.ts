export const bundledUserscriptVersion: string = import.meta.env.NZBSCOUT_USERSCRIPT_VERSION;

export function userscriptUpdateAvailable(installed: string | undefined) {
  if (!installed || !/^\d+\.\d+\.\d+$/.test(installed) || !bundledUserscriptVersion) return false;
  const installedParts = installed.split('.').map(Number);
  const availableParts = bundledUserscriptVersion.split('.').map(Number);
  for (let index = 0; index < availableParts.length; index++) {
    if (availableParts[index] !== installedParts[index]) return availableParts[index] > installedParts[index];
  }
  return false;
}
