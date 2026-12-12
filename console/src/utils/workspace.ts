export function projectName(workspacePath: string | undefined) {
  if (!workspacePath) return 'Default Workspace'
  const normalized = workspacePath.replace(/[\\/]+$/, '')
  const parts = normalized.split(/[\\/]/).filter(Boolean)
  return parts.length > 0 ? parts[parts.length - 1] : normalized
}

export function projectPathLabel(workspacePath: string | undefined) {
  return workspacePath || 'Default workspace'
}
