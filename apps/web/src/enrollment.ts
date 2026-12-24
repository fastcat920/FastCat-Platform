export const roles: Record<string, string> = {
  front: '前置',
  tunnel: '中继',
  exit: '落地',
  outlet: '出口',
}

// Quote a single POSIX argument. Never rely on the shell to parse an address,
// a URL or a nested command received from the UI.
function quote(value: string) {
  return "'" + value.replaceAll("'", "'\"'\"'") + "'"
}
export function installCommand(
  origin: string,
  hash: string,
  token: string,
  address: string,
  port?: string,
  user = 'root',
) {
  if (
    !/^https:\/\/(?:[a-zA-Z0-9.-]+|\[[0-9a-f:]+\])(:[0-9]+)?$/.test(origin) ||
    !/^[a-f0-9]{64}$/.test(hash) ||
    !/^[a-f0-9]{48}$/.test(token)
  )
    return ''
  const setup = [
    'set -eu',
    'umask 077',
    'f=$(mktemp)',
    'trap ' + quote('rm -f -- "$f"') + ' EXIT',
    'curl --proto \'=https\' -fsS --max-time 90 -o "$f" ' + quote(origin + '/agent-dist/install.sh'),
    'echo "' + hash + '  $f" | sha256sum -c -',
  ].join('; ')
  const install = 'bash "$f" ' + quote(origin) + ' managed'
  if (port === undefined)
    return ' (' + setup + "; printf '%s\\n' " + quote(token) + ' | ' + install + ')'
  const login = sshCommand(address, port, user, true)
  if (!login) return ''
  const remote = (user === 'root' ? '' : 'sudo -n ') + 'bash -c ' + quote(setup + '; ' + install)
  // A hidden read keeps the ticket out of the command line and shell history.
  const cmd = [
    'set -euo pipefail',
    "read -rs -p '粘贴单次凭证并按回车  ' secret",
    'echo',
    '[[ $secret =~ ^[a-f0-9]{48}$ ]] || { echo "凭证格式无效" >&2; exit 1; }',
    'printf \'%s\\n\' "$secret" | ' + login + ' ' + quote(remote),
  ].join('; ')
  return 'bash -c ' + quote(cmd)
}

export function sshCommand(address: string, port: string, user: string, install = false) {
  if (
    !/^[1-9][0-9]{0,4}$/.test(port) ||
    Number(port) > 65535 ||
    !/^[a-zA-Z_][a-zA-Z0-9_-]{0,31}$/.test(user) ||
    !/^[a-zA-Z0-9:][a-zA-Z0-9.:-]*$/.test(address)
  )
    return ''
  return (
    (install ? 'ssh -T' : 'ssh') +
    ' -o StrictHostKeyChecking=yes -o ForwardAgent=no -o ClearAllForwardings=yes -o ConnectTimeout=15 -p ' +
    port +
    ' -- ' +
    quote(user + '@' + address)
  )
}
