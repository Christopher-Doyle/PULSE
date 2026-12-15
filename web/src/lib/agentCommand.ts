/**
 * The agent command for a registration token. With replace, the agent keeps
 * its device and history and only receives a new credential.
 */
export function registerCommand(
  token: string,
  replace = false,
  origin = window.location.origin,
): string {
  return `pulse-agent register${replace ? " --replace" : ""} --server ${origin} --token ${token}`;
}
