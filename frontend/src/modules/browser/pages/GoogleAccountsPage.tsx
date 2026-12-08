import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  CheckCircle2,
  Copy,
  Download,
  Edit3,
  Eye,
  EyeOff,
  ExternalLink,
  KeyRound,
  ListChecks,
  LogIn,
  Play,
  Plus,
  RefreshCw,
  Search,
  ShieldAlert,
  ShieldCheck,
  Square,
  Terminal,
  Trash2,
  Upload,
} from 'lucide-react'
import { Badge, Button, Card, ConfirmModal, Input, Modal, Select, Textarea, toast } from '../../../shared/components'
import type { BrowserProxy } from '../types'
import {
  bindGoogleAccountProfile,
  deleteGoogleAccounts,
  exportGoogleAccounts,
  fetchBrowserProxies,
  fetchGoogleAccountsState,
  focusBrowserInstance,
  importGoogleAccounts,
  importGoogleAccountsFromFile,
  saveGoogleAccount,
  startBrowserInstance,
  startGoogleAccountBatchCheck,
  startGoogleAccountLogin,
  stopBrowserInstance,
  stopGoogleAccountTask,
  type GoogleAccount,
  type GoogleAccountSaveInput,
  type GoogleAccountSummary,
  type GoogleAccountTaskState,
} from '../api'

function StatusBadge({ status }: { status: GoogleAccount['status'] }) {
  switch (status) {
    case 'logged_in':
      return <Badge variant="info">已登录</Badge>
    case 'normal':
      return <Badge variant="success">正常高价值</Badge>
    case 'low_value':
      return <Badge variant="warning">低价值 (Recaptcha)</Badge>
    case 'disabled':
      return <Badge variant="error">已封号/停用</Badge>
    case 'not_found':
      return <Badge variant="error">账号不存在</Badge>
    case 'checking':
      return <Badge variant="info">检测中...</Badge>
    case 'logging_in':
      return <Badge variant="info">自动登录中...</Badge>
    case 'error':
      return <Badge variant="error">异常</Badge>
    default:
      return <Badge variant="default">未检测</Badge>
  }
}

export function GoogleAccountsPage() {
  const [accounts, setAccounts] = useState<GoogleAccount[]>([])
  const [summary, setSummary] = useState<GoogleAccountSummary>({
    total: 0,
    untested: 0,
    normal: 0,
    loggedIn: 0,
    lowValue: 0,
    disabled: 0,
    notFound: 0,
    error: 0,
  })
  const [task, setTask] = useState<GoogleAccountTaskState>({
    running: false,
    taskType: '',
    total: 0,
    completed: 0,
    currentMessage: '',
    logs: [],
  })
  const [proxies, setProxies] = useState<BrowserProxy[]>([])
  const [loading, setLoading] = useState(true)

  // Filters & selection
  const [statusFilter, setStatusFilter] = useState<string>('all')
  const [keyword, setKeyword] = useState('')
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set())
  const [lastSelectedId, setLastSelectedId] = useState<string | null>(null)
  const [defaultLoginProxyId, setDefaultLoginProxyId] = useState<string>('')
  const [loginConcurrency, setLoginConcurrency] = useState<number>(3)
  const [revealedPasswords, setRevealedPasswords] = useState<Set<string>>(new Set())
  const [showConsole, setShowConsole] = useState(true)

  // Batch select modal (paste list to auto-check matching accounts)
  const [batchSelectOpen, setBatchSelectOpen] = useState(false)
  const [batchSelectText, setBatchSelectText] = useState('')
  const [batchSelectSkipLoggedIn, setBatchSelectSkipLoggedIn] = useState(false)

  // Countdown timer for 2FA TOTP
  const [totpTick, setTotpTick] = useState<number>(() => 30 - (Math.floor(Date.now() / 1000) % 30))

  // Import modal
  const [importModalOpen, setImportModalOpen] = useState(false)
  const [importRawText, setImportRawText] = useState('')
  const [importDefaultStatus, setImportDefaultStatus] = useState('untested')
  const [importing, setImporting] = useState(false)

  // Export modal
  const [exportModalOpen, setExportModalOpen] = useState(false)
  const [exportFilter, setExportFilter] = useState('normal')
  const [exportFormat, setExportFormat] = useState<'full' | 'email' | 'prefix'>('full')
  const [exportText, setExportText] = useState('')
  const [exportLoading, setExportLoading] = useState(false)

  // Edit modal
  const [editModalOpen, setEditModalOpen] = useState(false)
  const [editForm, setEditForm] = useState<GoogleAccountSaveInput>({
    accountId: '',
    email: '',
    password: '',
    totpSecret: '',
    recoveryEmail: '',
    status: 'untested',
    statusReason: '',
    profileId: '',
    proxyId: '',
    notes: '',
    tags: [],
  })
  const [savingAccount, setSavingAccount] = useState(false)

  // Delete confirm
  const [deleteTargetIds, setDeleteTargetIds] = useState<string[]>([])
  const logEndRef = useRef<HTMLDivElement>(null)

  const loadState = useCallback(async (silent = false) => {
    if (!silent) setLoading(true)
    try {
      const state = await fetchGoogleAccountsState()
      setAccounts(state.accounts || [])
      setSummary(state.summary)
      setTask(state.task)
    } catch (err: any) {
      if (!silent) toast.error(err?.message || '读取谷歌账号库失败')
    } finally {
      if (!silent) setLoading(false)
    }
  }, [])

  useEffect(() => {
    void loadState(false)
    fetchBrowserProxies()
      .then((list) => setProxies(list || []))
      .catch(() => {})
  }, [loadState])

  // Poll every 1.5s while task is running, or when 30s TOTP window rolls over
  useEffect(() => {
    const timer = setInterval(() => {
      const rem = 30 - (Math.floor(Date.now() / 1000) % 30)
      setTotpTick(rem)
      if (task.running || rem === 30) {
        void loadState(true)
      }
    }, 1000)
    return () => clearInterval(timer)
  }, [task.running, loadState])

  useEffect(() => {
    if (task.running && showConsole) {
      logEndRef.current?.scrollIntoView({ behavior: 'smooth' })
    }
  }, [task.logs.length, task.running, showConsole])

  const filteredAccounts = useMemo(() => {
    const kw = keyword.trim().toLowerCase()
    return accounts.filter((acc) => {
      if (statusFilter !== 'all') {
        if (statusFilter === 'abnormal') {
          if (!['disabled', 'not_found', 'error'].includes(acc.status)) return false
        } else if (acc.status !== statusFilter) {
          return false
        }
      }
      if (!kw) return true
      return (
        acc.email.toLowerCase().includes(kw) ||
        acc.recoveryEmail.toLowerCase().includes(kw) ||
        acc.notes.toLowerCase().includes(kw) ||
        acc.statusReason.toLowerCase().includes(kw) ||
        acc.lastIp.toLowerCase().includes(kw) ||
        acc.profileName.toLowerCase().includes(kw)
      )
    })
  }, [accounts, statusFilter, keyword])

  const allFilteredSelected =
    filteredAccounts.length > 0 && filteredAccounts.every((acc) => selectedIds.has(acc.accountId))

  const toggleSelectAll = () => {
    if (allFilteredSelected) {
      const next = new Set(selectedIds)
      for (const acc of filteredAccounts) next.delete(acc.accountId)
      setSelectedIds(next)
    } else {
      const next = new Set(selectedIds)
      for (const acc of filteredAccounts) next.add(acc.accountId)
      setSelectedIds(next)
    }
  }

  const toggleSelectOne = (id: string, shiftKey = false) => {
    const next = new Set(selectedIds)
    if (shiftKey && lastSelectedId) {
      const idxA = filteredAccounts.findIndex((a) => a.accountId === lastSelectedId)
      const idxB = filteredAccounts.findIndex((a) => a.accountId === id)
      if (idxA !== -1 && idxB !== -1) {
        const [start, end] = idxA < idxB ? [idxA, idxB] : [idxB, idxA]
        const shouldSelect = !selectedIds.has(id)
        for (let i = start; i <= end; i++) {
          if (shouldSelect) next.add(filteredAccounts[i].accountId)
          else next.delete(filteredAccounts[i].accountId)
        }
        setSelectedIds(next)
        setLastSelectedId(id)
        return
      }
    }
    if (next.has(id)) next.delete(id)
    else next.add(id)
    setSelectedIds(next)
    setLastSelectedId(id)
  }

  const batchSelectAnalysis = useMemo(() => {
    const raw = batchSelectText.trim()
    if (!raw) {
      return { totalTokens: 0, matchedAccounts: [] as GoogleAccount[], unmatchedLines: [] as string[] }
    }
    const byEmail = new Map<string, GoogleAccount>()
    const byPrefix = new Map<string, GoogleAccount>()
    for (const acc of accounts) {
      const em = acc.email.trim().toLowerCase()
      byEmail.set(em, acc)
      const prefix = em.split('@')[0]
      if (prefix && !byPrefix.has(prefix)) {
        byPrefix.set(prefix, acc)
      }
    }

    const lines = raw.split(/\r?\n/)
    const matchedMap = new Map<string, GoogleAccount>()
    const unmatchedLines: string[] = []
    let totalTokens = 0

    for (const line of lines) {
      const trimmed = line.trim()
      if (!trimmed || trimmed.startsWith('#')) continue

      // Support single line with email|pwd|totp or email----pwd, or multiple comma/space-separated emails on one line
      const hasPipeOrDash = trimmed.includes('|') || trimmed.includes('----') || trimmed.includes('\t')
      const chunks = hasPipeOrDash ? [trimmed] : trimmed.split(/[\s,;，；]+/).filter(Boolean)

      for (const chunk of chunks) {
        const firstField = chunk.split(/\||\t|----/)[0]?.trim()
        if (!firstField) continue
        totalTokens++
        const key = firstField.toLowerCase()
        const acc =
          byEmail.get(key) ||
          byEmail.get(key.includes('@') ? key : `${key}@gmail.com`) ||
          byPrefix.get(key.split('@')[0])
        if (acc) {
          if (!batchSelectSkipLoggedIn || acc.status !== 'logged_in') {
            matchedMap.set(acc.accountId, acc)
          }
        } else {
          unmatchedLines.push(chunk)
        }
      }
    }

    return {
      totalTokens,
      matchedAccounts: Array.from(matchedMap.values()),
      unmatchedLines,
    }
  }, [batchSelectText, accounts, batchSelectSkipLoggedIn])

  const applyBatchSelect = (mode: 'replace' | 'append') => {
    if (batchSelectAnalysis.matchedAccounts.length === 0) {
      toast.warning('没有匹配到可勾选的账号')
      return
    }
    const next = mode === 'append' ? new Set(selectedIds) : new Set<string>()
    for (const acc of batchSelectAnalysis.matchedAccounts) {
      next.add(acc.accountId)
    }
    setSelectedIds(next)
    setBatchSelectOpen(false)
    toast.success(
      `${mode === 'append' ? '已追加勾选' : '已勾选'} ${batchSelectAnalysis.matchedAccounts.length} 个账号` +
        (batchSelectAnalysis.unmatchedLines.length > 0
          ? `（${batchSelectAnalysis.unmatchedLines.length} 条未在库中找到）`
          : ''),
    )
  }

  const selectQuickBatch = (kind: 'not_logged_in' | 'not_logged_in_5' | 'not_logged_in_10' | 'error' | 'invert' | 'clear') => {
    if (kind === 'clear') {
      setSelectedIds(new Set())
      return
    }
    if (kind === 'invert') {
      const next = new Set(selectedIds)
      for (const acc of filteredAccounts) {
        if (next.has(acc.accountId)) next.delete(acc.accountId)
        else next.add(acc.accountId)
      }
      setSelectedIds(next)
      return
    }
    let pool: GoogleAccount[] = []
    if (kind === 'error') {
      pool = filteredAccounts.filter((a) => a.status === 'error')
    } else {
      pool = filteredAccounts.filter((a) => a.status !== 'logged_in' && a.status !== 'low_value' && a.status !== 'disabled')
      if (kind === 'not_logged_in_5') pool = pool.slice(0, 5)
      if (kind === 'not_logged_in_10') pool = pool.slice(0, 10)
    }
    if (pool.length === 0) {
      toast.info('当前列表中没有符合条件的账号')
      return
    }
    setSelectedIds(new Set(pool.map((a) => a.accountId)))
    toast.success(`已勾选 ${pool.length} 个账号`)
  }

  const togglePasswordVisibility = (id: string) => {
    const next = new Set(revealedPasswords)
    if (next.has(id)) next.delete(id)
    else next.add(id)
    setRevealedPasswords(next)
  }

  const copyText = async (val: string, label: string) => {
    if (!val) return
    try {
      await navigator.clipboard.writeText(val)
      toast.success(`已复制${label}`)
    } catch {
      toast.error('复制失败')
    }
  }

  const handleImportSubmit = async () => {
    if (!importRawText.trim()) {
      toast.warning('请粘贴要导入的谷歌账号文本')
      return
    }
    setImporting(true)
    try {
      const res = await importGoogleAccounts(importRawText, importDefaultStatus)
      toast.success(`导入完成：新增 ${res.added} 个，更新 ${res.updated} 个`)
      setImportModalOpen(false)
      setImportRawText('')
      await loadState(true)
    } catch (err: any) {
      toast.error(err?.message || '导入失败')
    } finally {
      setImporting(false)
    }
  }

  const handleImportDefaultInventory = async () => {
    setImporting(true)
    try {
      const res = await importGoogleAccountsFromFile('/Users/libai/Documents/账号信息啥的/gmail商品库.txt')
      toast.success(`已从 gmail商品库.txt 同步 ${res.total} 个账号（新增 ${res.added}，更新 ${res.updated}）`)
      setImportModalOpen(false)
      await loadState(true)
    } catch (err: any) {
      toast.error(err?.message || '读取商品库文件失败')
    } finally {
      setImporting(false)
    }
  }

  const handleStartBatchCheck = async (targetIds?: string[]) => {
    const ids = targetIds ?? Array.from(selectedIds)
    try {
      setShowConsole(true)
      const st = await startGoogleAccountBatchCheck(ids)
      setTask(st)
      toast.success(ids.length > 0 ? `已启动 ${ids.length} 个账号的 1号1IP 筛查` : '已启动未检测账号的 1号1IP 批量筛查')
    } catch (err: any) {
      toast.error(err?.message || '启动筛查失败')
    }
  }

  const handleStartLogin = async (targetIds?: string[]) => {
    const ids = targetIds ?? Array.from(selectedIds)
    if (ids.length === 0) {
      toast.warning('请先勾选要自动登录的谷歌账号')
      return
    }
    const effectiveConcurrency = ids.length === 1 ? 1 : loginConcurrency
    try {
      setShowConsole(true)
      const st = await startGoogleAccountLogin(ids, defaultLoginProxyId, effectiveConcurrency)
      setTask(st)
      toast.success(
        ids.length > 1
          ? `已启动 ${ids.length} 个账号的并发自动登录 (并发数: ${Math.min(effectiveConcurrency, ids.length)})`
          : `已启动 1 个账号的全自动登录任务`,
      )
    } catch (err: any) {
      toast.error(err?.message || '启动自动登录失败')
    }
  }

  const handleStopTask = async () => {
    try {
      const st = await stopGoogleAccountTask()
      setTask(st)
      toast.info('已发送停止指令')
    } catch (err: any) {
      toast.error(err?.message || '停止任务失败')
    }
  }

  const handleBindOrStartProfile = async (acc: GoogleAccount) => {
    try {
      let profileId = acc.profileId
      if (!profileId) {
        const bound = await bindGoogleAccountProfile(acc.accountId, defaultLoginProxyId)
        profileId = bound.profileId
      }
      if (acc.profileRunning) {
        await focusBrowserInstance(profileId)
        toast.success(`已定位窗口: ${acc.email}`)
      } else {
        await startBrowserInstance(profileId)
        toast.success(`已启动实例: ${acc.email}`)
      }
      await loadState(true)
    } catch (err: any) {
      toast.error(err?.message || '操作实例失败')
    }
  }

  const handleStopProfile = async (acc: GoogleAccount) => {
    if (!acc.profileId) return
    try {
      await stopBrowserInstance(acc.profileId)
      toast.success(`已停止实例: ${acc.email}`)
      await loadState(true)
    } catch (err: any) {
      toast.error(err?.message || '停止实例失败')
    }
  }

  const openEditModal = (acc?: GoogleAccount) => {
    if (acc) {
      setEditForm({
        accountId: acc.accountId,
        email: acc.email,
        password: acc.password,
        totpSecret: acc.totpSecret,
        recoveryEmail: acc.recoveryEmail,
        status: acc.status,
        statusReason: acc.statusReason,
        profileId: acc.profileId,
        proxyId: acc.proxyId,
        notes: acc.notes,
        tags: acc.tags || [],
      })
    } else {
      setEditForm({
        accountId: '',
        email: '',
        password: '',
        totpSecret: '',
        recoveryEmail: '',
        status: 'untested',
        statusReason: '',
        profileId: '',
        proxyId: defaultLoginProxyId,
        notes: '',
        tags: [],
      })
    }
    setEditModalOpen(true)
  }

  const handleSaveAccount = async () => {
    if (!editForm.email.trim()) {
      toast.warning('请输入谷歌邮箱')
      return
    }
    setSavingAccount(true)
    try {
      await saveGoogleAccount(editForm)
      toast.success('已保存账号信息')
      setEditModalOpen(false)
      await loadState(true)
    } catch (err: any) {
      toast.error(err?.message || '保存失败')
    } finally {
      setSavingAccount(false)
    }
  }

  const handleConfirmDelete = async () => {
    if (deleteTargetIds.length === 0) return
    try {
      const count = await deleteGoogleAccounts(deleteTargetIds)
      toast.success(`已删除 ${count} 个谷歌账号`)
      const next = new Set(selectedIds)
      for (const id of deleteTargetIds) next.delete(id)
      setSelectedIds(next)
      setDeleteTargetIds([])
      await loadState(true)
    } catch (err: any) {
      toast.error(err?.message || '删除失败')
    }
  }

  const refreshExportPreview = useCallback(async (filter: string, fmt: 'full' | 'email' | 'prefix') => {
    setExportLoading(true)
    try {
      const txt = await exportGoogleAccounts(filter, fmt)
      setExportText(txt)
    } catch (err: any) {
      toast.error(err?.message || '生成导出内容失败')
    } finally {
      setExportLoading(false)
    }
  }, [])

  useEffect(() => {
    if (exportModalOpen) {
      void refreshExportPreview(exportFilter, exportFormat)
    }
  }, [exportModalOpen, exportFilter, exportFormat, refreshExportPreview])

  const abnormalCount = summary.disabled + summary.notFound + summary.error

  return (
    <div className="space-y-4">
      {/* 顶部统计筛选栏 */}
      <div className="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-6 gap-3">
        <button
          type="button"
          onClick={() => setStatusFilter('all')}
          className={`text-left p-3.5 rounded-lg border transition-all ${
            statusFilter === 'all'
              ? 'border-[var(--color-primary)] bg-[var(--color-primary)]/10'
              : 'border-[var(--color-border)] bg-[var(--color-bg-surface)] hover:bg-[var(--color-bg-hover)]'
          }`}
        >
          <div className="text-xs text-[var(--color-text-muted)]">全部账号</div>
          <div className="mt-1 text-2xl font-bold text-[var(--color-text-primary)]">{summary.total}</div>
        </button>

        <button
          type="button"
          onClick={() => setStatusFilter('normal')}
          className={`text-left p-3.5 rounded-lg border transition-all ${
            statusFilter === 'normal'
              ? 'border-emerald-500 bg-emerald-500/10'
              : 'border-[var(--color-border)] bg-[var(--color-bg-surface)] hover:bg-[var(--color-bg-hover)]'
          }`}
        >
          <div className="text-xs text-emerald-500 font-medium flex items-center gap-1">
            <ShieldCheck className="w-3.5 h-3.5" /> 正常高价值
          </div>
          <div className="mt-1 text-2xl font-bold text-emerald-500">{summary.normal}</div>
        </button>

        <button
          type="button"
          onClick={() => setStatusFilter('logged_in')}
          className={`text-left p-3.5 rounded-lg border transition-all ${
            statusFilter === 'logged_in'
              ? 'border-sky-500 bg-sky-500/10'
              : 'border-[var(--color-border)] bg-[var(--color-bg-surface)] hover:bg-[var(--color-bg-hover)]'
          }`}
        >
          <div className="text-xs text-sky-500 font-medium flex items-center gap-1">
            <CheckCircle2 className="w-3.5 h-3.5" /> 已登录绑环境
          </div>
          <div className="mt-1 text-2xl font-bold text-sky-500">{summary.loggedIn}</div>
        </button>

        <button
          type="button"
          onClick={() => setStatusFilter('low_value')}
          className={`text-left p-3.5 rounded-lg border transition-all ${
            statusFilter === 'low_value'
              ? 'border-amber-500 bg-amber-500/10'
              : 'border-[var(--color-border)] bg-[var(--color-bg-surface)] hover:bg-[var(--color-bg-hover)]'
          }`}
        >
          <div className="text-xs text-amber-500 font-medium flex items-center gap-1">
            <ShieldAlert className="w-3.5 h-3.5" /> 低价值 (Recaptcha)
          </div>
          <div className="mt-1 text-2xl font-bold text-amber-500">{summary.lowValue}</div>
        </button>

        <button
          type="button"
          onClick={() => setStatusFilter('untested')}
          className={`text-left p-3.5 rounded-lg border transition-all ${
            statusFilter === 'untested'
              ? 'border-[var(--color-primary)] bg-[var(--color-primary)]/10'
              : 'border-[var(--color-border)] bg-[var(--color-bg-surface)] hover:bg-[var(--color-bg-hover)]'
          }`}
        >
          <div className="text-xs text-[var(--color-text-muted)]">未检测</div>
          <div className="mt-1 text-2xl font-bold text-[var(--color-text-primary)]">{summary.untested}</div>
        </button>

        <button
          type="button"
          onClick={() => setStatusFilter('abnormal')}
          className={`text-left p-3.5 rounded-lg border transition-all ${
            statusFilter === 'abnormal'
              ? 'border-rose-500 bg-rose-500/10'
              : 'border-[var(--color-border)] bg-[var(--color-bg-surface)] hover:bg-[var(--color-bg-hover)]'
          }`}
        >
          <div className="text-xs text-rose-500 font-medium">封号 / 异常</div>
          <div className="mt-1 text-2xl font-bold text-rose-500">{abnormalCount}</div>
        </button>
      </div>

      {/* 操作工具栏 */}
      <Card className="p-4">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-wrap items-center gap-2.5 flex-1 min-w-[260px]">
            <div className="relative w-64">
              <Search className="w-4 h-4 absolute left-3 top-1/2 -translate-y-1/2 text-[var(--color-text-muted)]" />
              <input
                type="text"
                value={keyword}
                onChange={(e) => setKeyword(e.target.value)}
                placeholder="搜索邮箱、备注、IP、环境..."
                className="w-full pl-9 pr-3 py-1.5 text-sm rounded-md border border-[var(--color-border)] bg-[var(--color-bg-input)] text-[var(--color-text-primary)] focus:outline-none focus:border-[var(--color-primary)]"
              />
            </div>

            <div className="w-60">
              <Select
                value={defaultLoginProxyId}
                onChange={(e) => setDefaultLoginProxyId(e.target.value)}
                options={[
                  { value: '', label: '登录代理: 保持默认 (新建直连)' },
                  ...proxies.map((p) => ({
                    value: p.proxyId,
                    label: `代理: ${p.proxyName}`,
                  })),
                ]}
              />
            </div>

            <div className="w-32" title="批量自动登录时同时启动的浏览器窗口并发数">
              <Select
                value={String(loginConcurrency)}
                onChange={(e) => setLoginConcurrency(Number(e.target.value) || 3)}
                options={[
                  { value: '1', label: '并发: 1 个' },
                  { value: '2', label: '并发: 2 个' },
                  { value: '3', label: '并发: 3 个' },
                  { value: '5', label: '并发: 5 个' },
                  { value: '8', label: '并发: 8 个' },
                ]}
              />
            </div>

            <span className="text-xs text-[var(--color-text-muted)]">
              2FA 刷新倒计时: <strong className="text-[var(--color-primary)]">{totpTick}s</strong>
            </span>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <Button variant="secondary" size="sm" onClick={() => openEditModal()}>
              <Plus className="w-4 h-4 mr-1" /> 新增单号
            </Button>
            <Button variant="secondary" size="sm" onClick={() => setImportModalOpen(true)}>
              <Upload className="w-4 h-4 mr-1" /> 批量导入
            </Button>
            <Button
              variant="secondary"
              size="sm"
              onClick={() => setBatchSelectOpen(true)}
              title="粘贴一批邮箱或账号文本，一键批量匹配勾选"
            >
              <ListChecks className="w-4 h-4 mr-1" /> 批量导入勾选
            </Button>
            <Button variant="secondary" size="sm" onClick={() => setExportModalOpen(true)}>
              <Download className="w-4 h-4 mr-1" /> 分类导出
            </Button>
            <Button
              variant="secondary"
              size="sm"
              disabled={task.running}
              onClick={() => void handleStartBatchCheck()}
              title="严格 1个邮箱=1次IP轮换，区分 /challenge/recaptcha 与单IP字符验证码"
            >
              <RefreshCw className={`w-4 h-4 mr-1 ${task.running && task.taskType === 'check' ? 'animate-spin' : ''}`} />
              {selectedIds.size > 0 ? `1号1IP筛查 (${selectedIds.size})` : '1号1IP筛查未检测'}
            </Button>
            <Button
              variant="primary"
              size="sm"
              disabled={task.running || selectedIds.size === 0}
              onClick={() => void handleStartLogin()}
              title={`以 ${loginConcurrency} 并发自动创建同名指纹环境并完成 邮箱 -> 密码 -> 2FA TOTP 全流程登录`}
            >
              <LogIn className="w-4 h-4 mr-1" />
              并发自动登录 ({selectedIds.size})
            </Button>
            {selectedIds.size > 0 && (
              <Button
                variant="danger"
                size="sm"
                onClick={() => setDeleteTargetIds(Array.from(selectedIds))}
              >
                <Trash2 className="w-4 h-4 mr-1" /> 删除 ({selectedIds.size})
              </Button>
            )}
            <Button
              variant="secondary"
              size="sm"
              onClick={() => setShowConsole((v) => !v)}
              title="展开/收起自动化实时日志"
            >
              <Terminal className="w-4 h-4" />
            </Button>
          </div>
        </div>

        {/* 自动化任务进度与实时控制台 */}
        {(task.running || showConsole) && (
          <div className="mt-3 pt-3 border-t border-[var(--color-border)] space-y-2">
            <div className="flex items-center justify-between gap-2 text-xs">
              <div className="flex items-center gap-2">
                <span
                  className={`inline-block w-2 h-2 rounded-full ${
                    task.running ? 'bg-emerald-500 animate-pulse' : 'bg-slate-400'
                  }`}
                />
                <span className="font-medium text-[var(--color-text-primary)]">
                  {task.running ? '自动化任务运行中' : '控制台就绪'}
                </span>
                {task.currentMessage && (
                  <span className="text-[var(--color-text-secondary)]">— {task.currentMessage}</span>
                )}
              </div>
              <div className="flex items-center gap-2">
                {task.total > 0 && (
                  <span className="text-[var(--color-text-muted)]">
                    进度: {task.completed} / {task.total}
                  </span>
                )}
                {task.running && (
                  <Button variant="danger" size="sm" onClick={() => void handleStopTask()}>
                    <Square className="w-3.5 h-3.5 mr-1" /> 停止任务
                  </Button>
                )}
              </div>
            </div>

            {showConsole && (
              <div className="max-h-40 overflow-y-auto rounded bg-slate-950 text-slate-200 font-mono text-xs p-2.5 space-y-1">
                {task.logs.length === 0 ? (
                  <div className="text-slate-500">暂无日志</div>
                ) : (
                  task.logs.slice(-80).map((line, i) => (
                    <div key={i} className="leading-relaxed break-all">
                      {line}
                    </div>
                  ))
                )}
                <div ref={logEndRef} />
              </div>
            )}
          </div>
        )}
      </Card>

      {/* 账号列表表格 */}
      <Card className="overflow-hidden">
        {/* 快捷批量勾选条 */}
        <div className="px-3 py-2 border-b border-[var(--color-border)] bg-[var(--color-bg-subtle)]/60 flex flex-wrap items-center justify-between gap-2 text-xs">
          <div className="flex flex-wrap items-center gap-1.5">
            <span className="text-[var(--color-text-muted)] mr-1">
              已选 <strong className="text-[var(--color-primary)]">{selectedIds.size}</strong> / {filteredAccounts.length}
            </span>
            <button
              type="button"
              onClick={() => selectQuickBatch('not_logged_in_5')}
              className="px-2 py-0.5 rounded border border-[var(--color-border)] bg-[var(--color-bg-surface)] hover:border-[var(--color-primary)] text-[var(--color-text-secondary)] hover:text-[var(--color-primary)] transition-colors"
            >
              选 5 个未登录
            </button>
            <button
              type="button"
              onClick={() => selectQuickBatch('not_logged_in_10')}
              className="px-2 py-0.5 rounded border border-[var(--color-border)] bg-[var(--color-bg-surface)] hover:border-[var(--color-primary)] text-[var(--color-text-secondary)] hover:text-[var(--color-primary)] transition-colors"
            >
              选 10 个未登录
            </button>
            <button
              type="button"
              onClick={() => selectQuickBatch('not_logged_in')}
              className="px-2 py-0.5 rounded border border-[var(--color-border)] bg-[var(--color-bg-surface)] hover:border-[var(--color-primary)] text-[var(--color-text-secondary)] hover:text-[var(--color-primary)] transition-colors"
            >
              全选未登录
            </button>
            <button
              type="button"
              onClick={() => selectQuickBatch('error')}
              className="px-2 py-0.5 rounded border border-[var(--color-border)] bg-[var(--color-bg-surface)] hover:border-rose-500 text-[var(--color-text-secondary)] hover:text-rose-500 transition-colors"
            >
              全选异常重试
            </button>
            <button
              type="button"
              onClick={() => selectQuickBatch('invert')}
              className="px-2 py-0.5 rounded border border-[var(--color-border)] bg-[var(--color-bg-surface)] hover:border-[var(--color-primary)] text-[var(--color-text-secondary)] transition-colors"
            >
              反选
            </button>
            {selectedIds.size > 0 && (
              <button
                type="button"
                onClick={() => selectQuickBatch('clear')}
                className="px-2 py-0.5 rounded text-[var(--color-text-muted)] hover:text-rose-500 transition-colors"
              >
                清空勾选
              </button>
            )}
          </div>
          <span className="text-[11px] text-[var(--color-text-muted)]">
            提示：按住 <kbd className="px-1 py-0.5 rounded border border-[var(--color-border)] bg-[var(--color-bg-surface)] font-mono">Shift</kbd> 点击复选框可连续区间勾选，或点右上角「批量导入勾选」粘贴账号列表
          </span>
        </div>

        <div className="overflow-x-auto">
          <table className="w-full text-sm text-left">
            <thead className="text-xs uppercase bg-[var(--color-bg-subtle)] text-[var(--color-text-muted)] border-b border-[var(--color-border)]">
              <tr>
                <th className="px-3 py-3 w-10">
                  <input
                    type="checkbox"
                    checked={allFilteredSelected}
                    onChange={toggleSelectAll}
                    className="rounded border-[var(--color-border)]"
                  />
                </th>
                <th className="px-3 py-3">谷歌邮箱 (Email)</th>
                <th className="px-3 py-3">密码 (Password)</th>
                <th className="px-3 py-3">2FA 动态验证码 (TOTP)</th>
                <th className="px-3 py-3">价值 / 状态</th>
                <th className="px-3 py-3">绑定指纹环境</th>
                <th className="px-3 py-3 text-right">操作</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-[var(--color-border)]">
              {loading ? (
                <tr>
                  <td colSpan={7} className="px-4 py-12 text-center text-[var(--color-text-muted)]">
                    正在加载谷歌账号库...
                  </td>
                </tr>
              ) : filteredAccounts.length === 0 ? (
                <tr>
                  <td colSpan={7} className="px-4 py-12 text-center text-[var(--color-text-muted)]">
                    当前筛选条件下暂无谷歌账号，可点击右上角「批量导入」
                  </td>
                </tr>
              ) : (
                filteredAccounts.map((acc) => {
                  const isSelected = selectedIds.has(acc.accountId)
                  const showPwd = revealedPasswords.has(acc.accountId)
                  return (
                    <tr
                      key={acc.accountId}
                      className={`transition-colors ${
                        isSelected ? 'bg-[var(--color-primary)]/5' : 'hover:bg-[var(--color-bg-hover)]'
                      }`}
                    >
                      <td className="px-3 py-2.5">
                        <input
                          type="checkbox"
                          checked={isSelected}
                          onChange={() => {}}
                          onClick={(e) => toggleSelectOne(acc.accountId, e.shiftKey)}
                          className="rounded border-[var(--color-border)] cursor-pointer"
                        />
                      </td>

                      {/* 邮箱列 */}
                      <td className="px-3 py-2.5">
                        <div className="flex items-center gap-1.5">
                          <span className="font-medium text-[var(--color-text-primary)]">{acc.email}</span>
                          <button
                            type="button"
                            onClick={() => void copyText(acc.email, '邮箱')}
                            className="p-1 rounded hover:bg-[var(--color-bg-subtle)] text-[var(--color-text-muted)] hover:text-[var(--color-text-primary)]"
                            title="复制邮箱"
                          >
                            <Copy className="w-3.5 h-3.5" />
                          </button>
                        </div>
                        {(acc.recoveryEmail || acc.notes) && (
                          <div className="text-xs text-[var(--color-text-muted)] mt-0.5 truncate max-w-xs">
                            {acc.recoveryEmail && <span>辅邮: {acc.recoveryEmail} </span>}
                            {acc.notes && <span>· {acc.notes}</span>}
                          </div>
                        )}
                      </td>

                      {/* 密码列 */}
                      <td className="px-3 py-2.5">
                        {acc.password ? (
                          <div className="flex items-center gap-1.5 font-mono text-xs">
                            <span className="text-[var(--color-text-secondary)]">
                              {showPwd ? acc.password : '••••••••••'}
                            </span>
                            <button
                              type="button"
                              onClick={() => togglePasswordVisibility(acc.accountId)}
                              className="p-1 rounded hover:bg-[var(--color-bg-subtle)] text-[var(--color-text-muted)]"
                              title={showPwd ? '隐藏密码' : '显示密码'}
                            >
                              {showPwd ? <EyeOff className="w-3.5 h-3.5" /> : <Eye className="w-3.5 h-3.5" />}
                            </button>
                            <button
                              type="button"
                              onClick={() => void copyText(acc.password, '密码')}
                              className="p-1 rounded hover:bg-[var(--color-bg-subtle)] text-[var(--color-text-muted)]"
                              title="复制密码"
                            >
                              <Copy className="w-3.5 h-3.5" />
                            </button>
                          </div>
                        ) : (
                          <span className="text-xs text-[var(--color-text-muted)]">未设置</span>
                        )}
                      </td>

                      {/* 2FA TOTP 列 */}
                      <td className="px-3 py-2.5">
                        {acc.totpNow ? (
                          <div className="flex items-center gap-1.5">
                            <button
                              type="button"
                              onClick={() => void copyText(acc.totpNow, `2FA 验证码 (${acc.totpNow})`)}
                              className="inline-flex items-center gap-1.5 px-2 py-0.5 rounded bg-[var(--color-primary)]/10 text-[var(--color-primary)] font-mono font-semibold text-xs hover:bg-[var(--color-primary)]/20 transition-colors"
                              title="点击复制 6 位 2FA 动态码"
                            >
                              <KeyRound className="w-3 h-3" />
                              {acc.totpNow}
                            </button>
                            <span
                              className={`text-[11px] font-mono ${
                                totpTick <= 5 ? 'text-rose-500 font-bold' : 'text-[var(--color-text-muted)]'
                              }`}
                            >
                              {totpTick}s
                            </span>
                          </div>
                        ) : (
                          <span className="text-xs text-[var(--color-text-muted)]">—</span>
                        )}
                      </td>

                      {/* 状态列 */}
                      <td className="px-3 py-2.5">
                        <div className="flex flex-col gap-0.5">
                          <div>
                            <StatusBadge status={acc.status} />
                          </div>
                          {(acc.statusReason || acc.lastIp) && (
                            <div className="text-[11px] text-[var(--color-text-muted)] truncate max-w-[230px]" title={acc.statusReason}>
                              {acc.statusReason}
                              {acc.lastIp ? ` (${acc.lastIp})` : ''}
                            </div>
                          )}
                        </div>
                      </td>

                      {/* 绑定指纹实例列 */}
                      <td className="px-3 py-2.5">
                        {acc.profileId ? (
                          <div className="flex items-center gap-2">
                            <span
                              className={`w-2 h-2 rounded-full shrink-0 ${
                                acc.profileRunning ? 'bg-emerald-500' : 'bg-slate-400'
                              }`}
                            />
                            <span className="text-xs truncate max-w-[140px]" title={acc.profileName}>
                              {acc.profileName || '已绑定实例'}
                            </span>
                            <button
                              type="button"
                              onClick={() => void handleBindOrStartProfile(acc)}
                              className="text-xs text-[var(--color-primary)] hover:underline inline-flex items-center gap-0.5"
                            >
                              {acc.profileRunning ? (
                                <>
                                  <ExternalLink className="w-3 h-3" /> 唤醒
                                </>
                              ) : (
                                <>
                                  <Play className="w-3 h-3" /> 启动
                                </>
                              )}
                            </button>
                            {acc.profileRunning && (
                              <button
                                type="button"
                                onClick={() => void handleStopProfile(acc)}
                                className="text-xs text-rose-500 hover:underline"
                              >
                                停止
                              </button>
                            )}
                          </div>
                        ) : (
                          <button
                            type="button"
                            onClick={() => void handleBindOrStartProfile(acc)}
                            className="text-xs text-[var(--color-text-muted)] hover:text-[var(--color-primary)] underline"
                          >
                            + 创建并启动环境
                          </button>
                        )}
                      </td>

                      {/* 操作列 */}
                      <td className="px-3 py-2.5 text-right">
                        <div className="inline-flex items-center gap-1">
                          <Button
                            variant="primary"
                            size="sm"
                            disabled={task.running}
                            onClick={() => void handleStartLogin([acc.accountId])}
                            title="自动创建/启动指纹环境并完成 邮箱|密码|TOTP 全流程登录"
                          >
                            <LogIn className="w-3.5 h-3.5 mr-1" /> 登录
                          </Button>
                          <Button
                            variant="secondary"
                            size="sm"
                            disabled={task.running}
                            onClick={() => void handleStartBatchCheck([acc.accountId])}
                            title="轮换 IP 检测该账号是否触发 /challenge/recaptcha"
                          >
                            测活
                          </Button>
                          <button
                            type="button"
                            onClick={() => openEditModal(acc)}
                            className="p-1.5 rounded hover:bg-[var(--color-bg-subtle)] text-[var(--color-text-secondary)]"
                            title="编辑账号"
                          >
                            <Edit3 className="w-4 h-4" />
                          </button>
                          <button
                            type="button"
                            onClick={() => setDeleteTargetIds([acc.accountId])}
                            className="p-1.5 rounded hover:bg-rose-500/10 text-rose-500"
                            title="删除账号"
                          >
                            <Trash2 className="w-4 h-4" />
                          </button>
                        </div>
                      </td>
                    </tr>
                  )
                })
              )}
            </tbody>
          </table>
        </div>
      </Card>

      {/* 批量粘贴匹配勾选弹窗 */}
      <Modal
        open={batchSelectOpen}
        onClose={() => setBatchSelectOpen(false)}
        title="批量导入勾选（粘贴邮箱/账号列表自动选中）"
        width="680px"
      >
        <div className="space-y-4">
          <div className="p-3 rounded-md bg-[var(--color-bg-subtle)] border border-[var(--color-border)] text-xs text-[var(--color-text-secondary)]">
            直接粘贴需要勾选的账号列表，支持每行一个 <code className="text-[var(--color-primary)]">邮箱</code>、
            <code className="text-[var(--color-primary)]">邮箱前缀</code> 或完整 <code className="text-[var(--color-primary)]">邮箱|密码|TOTP密钥</code>（也支持空格/逗号分隔），系统会自动提取邮箱并在账号库中精准匹配勾选。
          </div>

          <div>
            <div className="flex items-center justify-between mb-1.5">
              <label className="text-xs font-medium text-[var(--color-text-secondary)]">
                待勾选账号列表
              </label>
              <label className="inline-flex items-center gap-1.5 text-xs text-[var(--color-text-secondary)] cursor-pointer select-none">
                <input
                  type="checkbox"
                  checked={batchSelectSkipLoggedIn}
                  onChange={(e) => setBatchSelectSkipLoggedIn(e.target.checked)}
                  className="rounded border-[var(--color-border)]"
                />
                自动排除已登录账号
              </label>
            </div>
            <Textarea
              rows={9}
              value={batchSelectText}
              onChange={(e) => setBatchSelectText(e.target.value)}
              placeholder={'faiellalyndsey@gmail.com\nkaercherkirstyyiha@gmail.com|password|TOTP\n或者只粘贴邮箱前缀每行一个...'}
              className="font-mono text-xs"
            />
          </div>

          {batchSelectAnalysis.totalTokens > 0 && (
            <div className="p-3 rounded-md border border-[var(--color-border)] bg-[var(--color-bg-surface)] text-xs space-y-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-3">
                  <span>
                    识别输入：<strong>{batchSelectAnalysis.totalTokens}</strong> 条
                  </span>
                  <span className="text-emerald-500">
                    匹配命中：<strong>{batchSelectAnalysis.matchedAccounts.length}</strong> 个
                  </span>
                  {batchSelectAnalysis.unmatchedLines.length > 0 && (
                    <span className="text-amber-500">
                      库中未找到：<strong>{batchSelectAnalysis.unmatchedLines.length}</strong> 条
                    </span>
                  )}
                </div>
                {batchSelectAnalysis.unmatchedLines.length > 0 && (
                  <button
                    type="button"
                    onClick={() => {
                      setImportRawText(batchSelectAnalysis.unmatchedLines.join('\n'))
                      setBatchSelectOpen(false)
                      setImportModalOpen(true)
                    }}
                    className="text-[var(--color-primary)] hover:underline"
                  >
                    将未找到的 {batchSelectAnalysis.unmatchedLines.length} 条带去批量导入 →
                  </button>
                )}
              </div>
              {batchSelectAnalysis.unmatchedLines.length > 0 && (
                <div className="text-[11px] text-[var(--color-text-muted)] max-h-20 overflow-y-auto font-mono bg-[var(--color-bg-subtle)] p-2 rounded">
                  未匹配项：{batchSelectAnalysis.unmatchedLines.slice(0, 20).join(' , ')}
                  {batchSelectAnalysis.unmatchedLines.length > 20 ? ' ...' : ''}
                </div>
              )}
            </div>
          )}

          <div className="flex items-center justify-between pt-2">
            <Button variant="secondary" onClick={() => setBatchSelectText('')} disabled={!batchSelectText}>
              清空输入
            </Button>
            <div className="flex items-center gap-2">
              <Button variant="secondary" onClick={() => setBatchSelectOpen(false)}>
                取消
              </Button>
              <Button
                variant="secondary"
                disabled={batchSelectAnalysis.matchedAccounts.length === 0}
                onClick={() => applyBatchSelect('append')}
              >
                追加勾选 ({batchSelectAnalysis.matchedAccounts.length})
              </Button>
              <Button
                variant="primary"
                disabled={batchSelectAnalysis.matchedAccounts.length === 0}
                onClick={() => applyBatchSelect('replace')}
              >
                替换勾选 ({batchSelectAnalysis.matchedAccounts.length})
              </Button>
            </div>
          </div>
        </div>
      </Modal>

      {/* 批量导入弹窗 */}
      <Modal
        open={importModalOpen}
        onClose={() => setImportModalOpen(false)}
        title="批量导入谷歌账号 (邮箱|密码|TOTP密钥)"
        width="680px"
      >
        <div className="space-y-4">
          <div className="flex items-center justify-between gap-2 p-3 rounded-md bg-[var(--color-bg-subtle)] border border-[var(--color-border)] text-xs">
            <div className="text-[var(--color-text-secondary)]">
              支持格式：<code className="text-[var(--color-primary)]">邮箱|密码|TOTP密钥|辅助邮箱</code>、
              <code className="text-[var(--color-primary)]">邮箱----密码----TOTP</code> 或仅 <code className="text-[var(--color-primary)]">邮箱前缀</code>。
              已存在的邮箱会自动补充更新密码和 TOTP 密钥。
            </div>
            <Button
              variant="secondary"
              size="sm"
              disabled={importing}
              onClick={() => void handleImportDefaultInventory()}
            >
              一键同步本地商品库 (gmail商品库.txt)
            </Button>
          </div>

          <div>
            <label className="block text-xs font-medium text-[var(--color-text-secondary)] mb-1">
              导入后初始状态
            </label>
            <Select
              value={importDefaultStatus}
              onChange={(e) => setImportDefaultStatus(e.target.value)}
              options={[
                { value: 'untested', label: '未检测 (若命中历史筛查记录则自动标记)' },
                { value: 'normal', label: '直接标记为：正常高价值' },
                { value: 'low_value', label: '直接标记为：低价值 (Recaptcha)' },
              ]}
            />
          </div>

          <div>
            <label className="block text-xs font-medium text-[var(--color-text-secondary)] mb-1">
              账号列表（每行一个）
            </label>
            <Textarea
              rows={10}
              value={importRawText}
              onChange={(e) => setImportRawText(e.target.value)}
              placeholder={'example1@gmail.com|MyPassword123|JBSWY3DPEHPK3PXP\nexample2@gmail.com|MyPassword456|KRSXG5CTMVRXEZLU|recovery@outlook.com'}
              className="font-mono text-xs"
            />
          </div>

          <div className="flex justify-end gap-2 pt-2">
            <Button variant="secondary" onClick={() => setImportModalOpen(false)}>
              取消
            </Button>
            <Button variant="primary" disabled={importing} onClick={() => void handleImportSubmit()}>
              {importing ? '正在导入...' : '确认导入'}
            </Button>
          </div>
        </div>
      </Modal>

      {/* 分类导出弹窗 */}
      <Modal
        open={exportModalOpen}
        onClose={() => setExportModalOpen(false)}
        title="分类导出谷歌账号"
        width="680px"
      >
        <div className="space-y-4">
          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="block text-xs font-medium text-[var(--color-text-secondary)] mb-1">
                筛选要导出的账号类型
              </label>
              <Select
                value={exportFilter}
                onChange={(e) => setExportFilter(e.target.value)}
                options={[
                  { value: 'normal', label: `正常高价值账号 (${summary.normal})` },
                  { value: 'normal_and_logged_in', label: `所有可用账号：正常 + 已登录 (${summary.normal + summary.loggedIn})` },
                  { value: 'logged_in', label: `已登录账号 (${summary.loggedIn})` },
                  { value: 'low_value', label: `低价值 Recaptcha 账号 (${summary.lowValue})` },
                  { value: 'untested', label: `未检测账号 (${summary.untested})` },
                  { value: 'all', label: `全部账号 (${summary.total})` },
                ]}
              />
            </div>

            <div>
              <label className="block text-xs font-medium text-[var(--color-text-secondary)] mb-1">
                导出格式
              </label>
              <Select
                value={exportFormat}
                onChange={(e) => setExportFormat(e.target.value as 'full' | 'email' | 'prefix')}
                options={[
                  { value: 'full', label: '完整格式 (邮箱|密码|TOTP密钥)' },
                  { value: 'email', label: '仅完整邮箱 (xxx@gmail.com)' },
                  { value: 'prefix', label: '仅邮箱前缀 (xxx)' },
                ]}
              />
            </div>
          </div>

          <div>
            <Textarea
              rows={12}
              readOnly
              value={exportLoading ? '正在生成...' : exportText}
              className="font-mono text-xs"
            />
          </div>

          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setExportModalOpen(false)}>
              关闭
            </Button>
            <Button
              variant="primary"
              onClick={() => void copyText(exportText, '导出文本')}
              disabled={!exportText}
            >
              <Copy className="w-4 h-4 mr-1" /> 一键复制全部
            </Button>
          </div>
        </div>
      </Modal>

      {/* 新增 / 编辑单号弹窗 */}
      <Modal
        open={editModalOpen}
        onClose={() => setEditModalOpen(false)}
        title={editForm.accountId ? '编辑谷歌账号' : '新增谷歌账号'}
        width="540px"
      >
        <div className="space-y-3">
          <div>
            <label className="block text-xs font-medium text-[var(--color-text-secondary)] mb-1">
              谷歌邮箱 *
            </label>
            <Input
              value={editForm.email}
              onChange={(e) => setEditForm({ ...editForm, email: e.target.value })}
              placeholder="example@gmail.com"
            />
          </div>

          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="block text-xs font-medium text-[var(--color-text-secondary)] mb-1">
                登录密码
              </label>
              <Input
                value={editForm.password}
                onChange={(e) => setEditForm({ ...editForm, password: e.target.value })}
                placeholder="输入密码"
              />
            </div>
            <div>
              <label className="block text-xs font-medium text-[var(--color-text-secondary)] mb-1">
                2FA TOTP 密钥 (Base32)
              </label>
              <Input
                value={editForm.totpSecret}
                onChange={(e) => setEditForm({ ...editForm, totpSecret: e.target.value })}
                placeholder="如 JBSWY3DPEHPK3PXP"
              />
            </div>
          </div>

          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="block text-xs font-medium text-[var(--color-text-secondary)] mb-1">
                辅助邮箱 (可选)
              </label>
              <Input
                value={editForm.recoveryEmail}
                onChange={(e) => setEditForm({ ...editForm, recoveryEmail: e.target.value })}
                placeholder="recovery@example.com"
              />
            </div>
            <div>
              <label className="block text-xs font-medium text-[var(--color-text-secondary)] mb-1">
                状态
              </label>
              <Select
                value={editForm.status}
                onChange={(e) => setEditForm({ ...editForm, status: e.target.value })}
                options={[
                  { value: 'untested', label: '未检测' },
                  { value: 'normal', label: '正常高价值' },
                  { value: 'logged_in', label: '已登录' },
                  { value: 'low_value', label: '低价值 (Recaptcha)' },
                  { value: 'disabled', label: '已封号/停用' },
                  { value: 'not_found', label: '账号不存在' },
                  { value: 'error', label: '异常' },
                ]}
              />
            </div>
          </div>

          <div>
            <label className="block text-xs font-medium text-[var(--color-text-secondary)] mb-1">
              备注说明
            </label>
            <Input
              value={editForm.notes}
              onChange={(e) => setEditForm({ ...editForm, notes: e.target.value })}
              placeholder="例如：美区老号 / 已绑卡..."
            />
          </div>

          <div className="flex justify-end gap-2 pt-2">
            <Button variant="secondary" onClick={() => setEditModalOpen(false)}>
              取消
            </Button>
            <Button variant="primary" disabled={savingAccount} onClick={() => void handleSaveAccount()}>
              {savingAccount ? '保存中...' : '保存'}
            </Button>
          </div>
        </div>
      </Modal>

      {/* 删除确认弹窗 */}
      <ConfirmModal
        open={deleteTargetIds.length > 0}
        onClose={() => setDeleteTargetIds([])}
        onConfirm={() => void handleConfirmDelete()}
        title="确认删除谷歌账号"
        content={`确定要从谷歌账号库中删除选中的 ${deleteTargetIds.length} 个账号吗？（不会删除已创建的浏览器环境实例）`}
        confirmText="确认删除"
        danger
      />
    </div>
  )
}
