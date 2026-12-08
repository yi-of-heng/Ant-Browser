import { getBindings } from './runtime'

export type GoogleAccountStatus =
  | 'untested'
  | 'checking'
  | 'logging_in'
  | 'normal'
  | 'logged_in'
  | 'low_value'
  | 'disabled'
  | 'not_found'
  | 'error'

export interface GoogleAccount {
  accountId: string
  email: string
  password: string
  totpSecret: string
  recoveryEmail: string
  status: GoogleAccountStatus
  statusReason: string
  profileId: string
  profileName: string
  profileRunning: boolean
  profileDebugPort: number
  proxyId: string
  lastIp: string
  lastCheckedAt: string
  lastLoginAt: string
  notes: string
  tags: string[]
  totpNow: string
  totpRemainingSec: number
  createdAt: string
  updatedAt: string
}

export interface GoogleAccountSummary {
  total: number
  untested: number
  normal: number
  loggedIn: number
  lowValue: number
  disabled: number
  notFound: number
  error: number
}

export interface GoogleAccountTaskState {
  running: boolean
  taskType: string
  total: number
  completed: number
  currentMessage: string
  logs: string[]
}

export interface GoogleAccountStateResponse {
  accounts: GoogleAccount[]
  summary: GoogleAccountSummary
  task: GoogleAccountTaskState
  totpRemainingSec: number
}

export interface GoogleAccountImportResult {
  added: number
  updated: number
  total: number
}

export interface GoogleAccountSaveInput {
  accountId?: string
  email: string
  password: string
  totpSecret: string
  recoveryEmail: string
  status: string
  statusReason: string
  profileId: string
  proxyId: string
  notes: string
  tags: string[]
}

export async function fetchGoogleAccountsState(): Promise<GoogleAccountStateResponse> {
  const bindings: any = await getBindings()
  if (bindings?.GoogleAccountGetState) {
    return await bindings.GoogleAccountGetState()
  }
  return {
    accounts: [],
    summary: {
      total: 0,
      untested: 0,
      normal: 0,
      loggedIn: 0,
      lowValue: 0,
      disabled: 0,
      notFound: 0,
      error: 0,
    },
    task: {
      running: false,
      taskType: '',
      total: 0,
      completed: 0,
      currentMessage: '',
      logs: [],
    },
    totpRemainingSec: 30 - (Math.floor(Date.now() / 1000) % 30),
  }
}

export async function importGoogleAccounts(
  rawText: string,
  defaultStatus = 'untested',
): Promise<GoogleAccountImportResult> {
  const bindings: any = await getBindings()
  if (bindings?.GoogleAccountImport) {
    return await bindings.GoogleAccountImport(rawText, defaultStatus)
  }
  throw new Error('后端未连接')
}

export async function importGoogleAccountsFromFile(
  filePath = '',
): Promise<GoogleAccountImportResult> {
  const bindings: any = await getBindings()
  if (bindings?.GoogleAccountImportFromFile) {
    return await bindings.GoogleAccountImportFromFile(filePath)
  }
  throw new Error('后端未连接')
}

export async function saveGoogleAccount(input: GoogleAccountSaveInput): Promise<GoogleAccount> {
  const bindings: any = await getBindings()
  if (bindings?.GoogleAccountSave) {
    return await bindings.GoogleAccountSave({
      accountId: input.accountId || '',
      email: input.email,
      password: input.password,
      totpSecret: input.totpSecret,
      recoveryEmail: input.recoveryEmail,
      status: input.status,
      statusReason: input.statusReason,
      profileId: input.profileId,
      proxyId: input.proxyId,
      notes: input.notes,
      tags: input.tags || [],
    })
  }
  throw new Error('后端未连接')
}

export async function deleteGoogleAccounts(accountIds: string[]): Promise<number> {
  const bindings: any = await getBindings()
  if (bindings?.GoogleAccountDelete) {
    return await bindings.GoogleAccountDelete(accountIds)
  }
  throw new Error('后端未连接')
}

export async function exportGoogleAccounts(
  statusFilter: string,
  format: 'full' | 'email' | 'prefix' = 'full',
): Promise<string> {
  const bindings: any = await getBindings()
  if (bindings?.GoogleAccountExport) {
    return await bindings.GoogleAccountExport(statusFilter, format)
  }
  return ''
}

export async function bindGoogleAccountProfile(
  accountId: string,
  proxyId = '',
): Promise<GoogleAccount> {
  const bindings: any = await getBindings()
  if (bindings?.GoogleAccountBindProfile) {
    return await bindings.GoogleAccountBindProfile(accountId, proxyId)
  }
  throw new Error('后端未连接')
}

export async function startGoogleAccountBatchCheck(
  accountIds: string[],
): Promise<GoogleAccountTaskState> {
  const bindings: any = await getBindings()
  if (bindings?.GoogleAccountStartBatchCheck) {
    return await bindings.GoogleAccountStartBatchCheck(accountIds)
  }
  throw new Error('后端未连接')
}

export async function startGoogleAccountLogin(
  accountIds: string[],
  proxyId = '',
  concurrency = 3,
): Promise<GoogleAccountTaskState> {
  const bindings: any = await getBindings()
  if (bindings?.GoogleAccountStartLogin) {
    return await bindings.GoogleAccountStartLogin(accountIds, proxyId, concurrency)
  }
  throw new Error('后端未连接')
}

export async function stopGoogleAccountTask(): Promise<GoogleAccountTaskState> {
  const bindings: any = await getBindings()
  if (bindings?.GoogleAccountStopTask) {
    return await bindings.GoogleAccountStopTask()
  }
  throw new Error('后端未连接')
}
