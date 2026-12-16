// SSL 证书管理：实时查询阿里云 CAS（2020-04-07），按正式/个人测试/上传/CSR 四类展示。
// 后端 GET /api/ssl-certificates?account_id=xxx 遍历所有启用的阿里云账号拉取证书与 CSR。
(function () {
  const { ref, computed, onMounted } = CloudCore.Vue;
  const { authFetch, showToast } = CloudCore;

  const tabs = [
    { key: 'BUY', label: '正式证书', icon: 'fas fa-certificate' },
    { key: 'TEST', label: '个人测试证书', icon: 'fas fa-flask' },
    { key: 'UPLOAD', label: '上传证书', icon: 'fas fa-upload' },
    { key: 'CSR', label: 'CSR 管理', icon: 'fas fa-key' },
  ];

  const certColumns = [
    { key: 'certName', label: '证书名称' },
    { key: 'domain', label: '绑定域名' },
    { key: 'account', label: '云账号' },
    { key: 'certType', label: '证书类型' },
    { key: 'brand', label: '品牌' },
    { key: 'expireDate', label: '到期时间' },
    { key: 'daysLeft', label: '剩余天数' },
    { key: 'status', label: '状态' },
  ];
  const csrColumns = [
    { key: 'certName', label: 'CSR 名称' },
    { key: 'domain', label: '主域名' },
    { key: 'account', label: '云账号' },
    { key: 'certType', label: '算法' },
    { key: 'brand', label: '组织' },
    { key: 'expireDate', label: '备用域名' },
    { key: 'daysLeft', label: '密钥长度' },
    { key: 'status', label: '私钥' },
  ];

  const STATUS_MAP = {
    issued: '已签发', willExpire: '即将过期', expired: '已过期', revoked: '已吊销',
  };

  function tsToDate(ms) {
    if (!ms || ms <= 0) return '-';
    const d = new Date(Number(ms));
    if (isNaN(d.getTime())) return '-';
    return d.toLocaleDateString('zh-CN', { year: 'numeric', month: '2-digit', day: '2-digit' });
  }

  CloudCore.mountPage({
    key: 'sslCertificates',
    title: 'SSL 证书管理',
    icon: 'fas fa-lock',
    hasNavDir: true,
    template: document.getElementById('page-template').innerHTML,
    setup() {
      const activeTab = ref('BUY');
      const filters = ref({ account: '', keyword: '' });
      const sortKey = ref('daysLeft');
      const sortAsc = ref(true);
      const loading = ref(false);
      const certRows = ref([]);
      const csrRows = ref([]);
      const accounts = ref([]);
      const fetchErrors = ref([]);
      const navDirKeyword = ref('');

      const filteredAccounts = computed(() => {
        const kw = (navDirKeyword.value || '').trim().toLowerCase();
        if (!kw) return accounts.value;
        return accounts.value.filter(a => {
          const site = a.site === 'cn' ? '国内站' : '国际站';
          return (a.account_name || '').toLowerCase().includes(kw) ||
            (a.account_id || '').toLowerCase().includes(kw) ||
            (a.site || '').toLowerCase().includes(kw) ||
            site.includes(kw);
        });
      });
      const accountScopedCertRows = computed(() => filters.value.account
        ? certRows.value.filter(r => r.accountID === filters.value.account)
        : certRows.value);
      const accountScopedCsrRows = computed(() => filters.value.account
        ? csrRows.value.filter(r => r.accountID === filters.value.account)
        : csrRows.value);
      const selectedAccountName = computed(() => {
        if (!filters.value.account) return '全部账号';
        const a = accounts.value.find(x => x.account_id === filters.value.account);
        return a ? a.account_name + '（' + (a.site === 'cn' ? '国内站' : '国际站') + '）' : '已选账号';
      });

      function selectAccount(accountID) { filters.value.account = accountID; }

      // 证书 -> 表格行（字段对齐 CAS 返回）
      function mapCert(c) {
        let daysLeft = 0;
        if (c.not_after > 0) daysLeft = Math.floor((Number(c.not_after) - Date.now()) / 86400000);
        return {
          id: c.certificate_id || c.certificate_name,
          category: c.certificate_source || 'BUY',
          certName: c.certificate_name || c.certificate_id || '-',
          domain: c.domain || c.common_name || (c.subject_alt_names || []).join(', ') || '-',
          accountID: c.account_id || '',
          account: c.account_name || c.account_id || '-',
          certType: c.certificate_type || c.certificate_source || '-',
          brand: c.brand || '-',
          expireDate: tsToDate(c.not_after),
          daysLeft,
          status: STATUS_MAP[c.status] || c.status || '-',
        };
      }

      // CSR -> 表格行（ListCsr 无到期时间/状态字段，用备用域名、密钥长度、私钥状态填充）
      function mapCsr(c) {
        return {
          id: 'csr-' + c.csr_id,
          category: 'CSR',
          certName: c.name || '-',
          domain: c.common_name || '-',
          accountID: c.account_id || '',
          account: c.account_name || c.account_id || '-',
          certType: c.algorithm || '-',
          brand: c.corp_name || '-',
          expireDate: c.sans || '-',
          daysLeft: c.key_size || 0,
          status: c.has_private_key ? '有私钥' : '无私钥',
        };
      }

      async function loadData() {
        loading.value = true;
        try {
          const res = await authFetch('/api/ssl-certificates');
          const json = await res.json();
          if (json.code !== 0) throw new Error(json.msg || '查询失败');
          const data = json.data || {};
          certRows.value = (data.certificates || []).map(mapCert);
          csrRows.value = (data.csrs || []).map(mapCsr);
          accounts.value = data.accounts || [];
          fetchErrors.value = data.errors || [];
          if (fetchErrors.value.length) {
            showToast('部分账号查询失败：' + fetchErrors.value.map(e => e.account_name).join('、'), 'error');
          }
        } catch (e) {
          showToast('加载 SSL 证书失败：' + (e.message || e), 'error');
        } finally {
          loading.value = false;
        }
      }

      onMounted(loadData);

      function rowsByTab(key) {
        if (key === 'CSR') return accountScopedCsrRows.value;
        return accountScopedCertRows.value.filter(r => r.category === key);
      }

      const currentRows = computed(() => {
        let list = rowsByTab(activeTab.value);
        const kw = (filters.value.keyword || '').trim().toLowerCase();
        if (kw) list = list.filter(r => (r.certName || '').toLowerCase().includes(kw) || (r.domain || '').toLowerCase().includes(kw) || (r.certType || '').toLowerCase().includes(kw) || (r.brand || '').toLowerCase().includes(kw));
        const key = sortKey.value;
        const asc = sortAsc.value ? 1 : -1;
        return list.slice().sort((a, b) => {
          const va = a[key], vb = b[key];
          if (typeof va === 'number' && typeof vb === 'number') return (va - vb) * asc;
          return String(va || '').localeCompare(String(vb || '')) * asc;
        });
      });

      const columns = computed(() => activeTab.value === 'CSR' ? csrColumns : certColumns);

      function countDays(days) {
        return accountScopedCertRows.value.filter(r => r.daysLeft <= days && r.daysLeft >= 0).length;
      }
      function sortBy(key) {
        if (sortKey.value === key) sortAsc.value = !sortAsc.value;
        else { sortKey.value = key; sortAsc.value = true; }
      }
      function dayClass(d) {
        if (d < 0) return 'danger';
        if (d <= 30) return 'warn';
        return 'ok';
      }
      function typeTagClass(row) {
        if (row.category === 'CSR') return 'blue';
        if (row.category === 'TEST') return 'gray';
        if (row.category === 'UPLOAD') return 'orange';
        return 'green';
      }
      function statusTagClass(status) {
        if (status === '已过期' || status === '已吊销') return 'red';
        if (status === '即将过期' || status === '无私钥') return 'orange';
        if (status === '已签发' || status === '有私钥') return 'green';
        return 'gray';
      }
      function barWidth(d) {
        const pct = Math.max(0, Math.min(100, (d / 365) * 100));
        return pct + '%';
      }
      function barColor(d) {
        if (d < 0) return '#d03050';
        if (d <= 30) return '#e07b16';
        return '#1a7f45';
      }

      return {
        tabs, activeTab, filters, loading, certRows, csrRows, accounts, fetchErrors,
        navDirKeyword, filteredAccounts, accountScopedCertRows, accountScopedCsrRows,
        selectedAccountName, selectAccount,
        rowsByTab, currentRows, columns, sortKey, sortAsc, countDays, sortBy,
        dayClass, typeTagClass, statusTagClass, barWidth, barColor, loadData,
      };
    },
  });
})();
