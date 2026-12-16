/* 资源包 · 独立页面业务脚本（只依赖 CloudCore） */
(function () {
  'use strict';

  const { ref, computed, watch, onMounted, nextTick } = CloudCore.Vue;
  const { authFetch, showToast, logout } = CloudCore;

  CloudCore.mountPage({
    key: 'resourcePackages',
    title: '资源包',
    icon: 'fa-cubes',
    hasNavDir: true,
    template: document.getElementById('page-template').innerHTML,
    setup() {
      const rpLoading = ref(false);
      const rpList = ref([]);
      const rpAccounts = ref([]);
      const rpErrors = ref([]);
      const rpLastSyncAt = ref('');
      const rpFilters = ref({ account: '', keyword: '', onlyRemaining: false });
      const navDirKeyword = ref('');
      const rpExpanded = ref({});

      const rpUsageVisible = ref(false);
      const rpUsageLoading = ref(false);
      const rpUsageTitle = ref('');
      const rpUsageGranularity = ref('day');
      const rpUsageDays = ref(7);
      const rpUsageList = ref([]);
      const rpUsageUnit = ref('');       // 资源包单位（GB / 万次 / 个 等），来自资源包组
      const rpHoverBar = ref(null);      // 当前鼠标悬停的柱子 { bucket, used, snapshots }
      let rpUsageGroup = null;

      // 排序档位：0=正在使用(已开始消耗) 1=有效未用 2=已用完/其它
      function rpSortRank(item, stateField, firstField) {
        const state = item[stateField];
        if (state === 'active') {
          return item[firstField] ? 0 : 1;
        }
        return 2;
      }
      function rpSortTime(v) {
        if (!v) return '';
        const n = Date.parse(String(v).replace(/-/g, '/'));
        return isNaN(n) ? String(v) : String(n).padStart(16, '0');
      }
      // 排序：正在使用在前，有效未用次之，用完/其它垫底；用完的按用完时间(exhausted_at)排序
      function rpSortGroups(list) {
        return list.slice().sort((a, b) => {
          const ra = rpSortRank(a, 'state', 'first_used_at');
          const rb = rpSortRank(b, 'state', 'first_used_at');
          if (ra !== rb) return ra - rb;
          // 用完组：按用完时间排序（新的在前）
          if (ra === 2) {
            const ta = rpSortTime(a.exhausted_at);
            const tb = rpSortTime(b.exhausted_at);
            if (ta !== tb) return tb.localeCompare(ta);
          }
          // 同档：正在使用的按开始使用时间（新的在前），有效未用按失效时间（近的在前）
          const ka = ra === 0 ? rpSortTime(a.first_used_at) : rpSortTime(a.expiry_time);
          const kb = ra === 0 ? rpSortTime(b.first_used_at) : rpSortTime(b.expiry_time);
          if (ka !== kb) return kb.localeCompare(ka);
          return String(a.key || '').localeCompare(String(b.key || ''));
        });
      }
      const filteredResourcePackages = computed(() => {
        const kw = (rpFilters.value.keyword || '').trim().toLowerCase();
        const matched = rpList.value.filter(it => {
          if (rpFilters.value.account && it.account_id !== rpFilters.value.account) return false;
          if (rpFilters.value.onlyRemaining && !(it.remaining_num > 0)) return false;
          if (!kw) return true;
          return (it.account_name || '').toLowerCase().includes(kw) ||
            (it.key || '').toLowerCase().includes(kw) ||
            (it.product_code || '').toLowerCase().includes(kw) ||
            (it.commodity_code || '').toLowerCase().includes(kw) ||
            (it.product_name || '').toLowerCase().includes(kw) ||
            (it.package_type || '').toLowerCase().includes(kw);
        });
        const sorted = rpSortGroups(matched);
        // 组内实例同样排序，且不修改原始数据
        return sorted.map(g => ({
          ...g,
          instances: (g.instances || []).slice().sort((a, b) => {
            const ra = rpSortRank(a, 'current_state', 'first_used_at');
            const rb = rpSortRank(b, 'current_state', 'first_used_at');
            if (ra !== rb) return ra - rb;
            if (ra === 2) {
              const ta = rpSortTime(a.exhausted_at);
              const tb = rpSortTime(b.exhausted_at);
              if (ta !== tb) return tb.localeCompare(ta);
            }
            const ka = ra === 0 ? rpSortTime(a.first_used_at) : rpSortTime(a.expiry_time);
            const kb = ra === 0 ? rpSortTime(b.first_used_at) : rpSortTime(b.expiry_time);
            if (ka !== kb) return kb.localeCompare(ka);
            return String(a.instance_id || '').localeCompare(String(b.instance_id || ''));
          }),
        }));
      });

      function rpSelectAccount(accountId) { rpFilters.value.account = accountId; }
      function formatNum(v) {
        const n = Number(v || 0);
        if (!isFinite(n)) return '-';
        return Number.isInteger(n) ? String(n) : n.toFixed(2);
      }
      function rpStateLabel(item) {
        if (item.low_stock && item.state === 'active') return '即将用完';
        if (item.state === 'active') return '有效';
        if (item.state === 'exhausted') return '已用完';
        if (item.state === 'missing') return '已消失';
        return item.state || '-';
      }
      function rpStateClass(item) {
        if (item.low_stock && item.state === 'active') return 'tag-warning';
        if (item.state === 'active') return 'tag-success';
        if (item.state === 'exhausted') return 'tag-default';
        return 'tag-warning';
      }
      function isExpanded(key) { return !!rpExpanded.value[key]; }
      function toggleGroup(key) { rpExpanded.value[key] = !rpExpanded.value[key]; }
      function rpInstanceStateLabel(inst) {
        if (inst.current_state === 'active') return '有效';
        if (inst.current_state === 'exhausted') return '已用完';
        if (inst.current_state === 'missing') return '已消失';
        return inst.current_state || '-';
      }
      function rpInstanceStateClass(inst) {
        if (inst.current_state === 'active') return 'tag-success';
        if (inst.current_state === 'exhausted') return 'tag-default';
        return 'tag-warning';
      }
      function rpTime(v) {
        if (!v) return '-';
        if (/^\d{4}-\d{2}-\d{2} /.test(v)) return v;
        const d = new Date(v);
        if (isNaN(d.getTime())) return v;
        const p = n => String(n).padStart(2, '0');
        return d.getFullYear() + '-' + p(d.getMonth() + 1) + '-' + p(d.getDate()) + ' ' + p(d.getHours()) + ':' + p(d.getMinutes());
      }
      function productLabel(code) {
        const map = {
          ossbag: 'OSS存储包', cdnbag: 'CDN流量包', flowbag: '全站加速包', livebag: '直播流量包',
          vodbag: '视频点播包', dcdn: '全站加速', slbbag: 'SLB包', nlb: 'NLB包',
          rds: 'RDS包', redis: 'Redis包', mongodb: 'MongoDB包', nasbag: 'NAS包',
          fc: '函数计算包', ecs: 'ECS包', wafbag: 'WAF包', ddosbag: 'DDoS包', cdn: 'CDN包',
        };
        return map[code] || code || '-';
      }

      async function fetchResourcePackages() {
        rpLoading.value = true;
        try {
          const res = await authFetch('/api/resource-packages');
          const json = await res.json();
          if (json.code === 401) { logout(); return; }
          if (json.code === 0) {
            rpList.value = json.data.list || [];
            rpAccounts.value = json.data.accounts || [];
            rpErrors.value = json.data.errors || [];
            rpLastSyncAt.value = json.data.last_sync_at || '';
          } else {
            showToast(json.msg || '查询失败', 'error');
          }
        } catch (e) {
          showToast('网络请求失败: ' + e.message, 'error');
        } finally {
          rpLoading.value = false;
        }
      }

      function openUsage(inst, group) {
        rpUsageGroup = inst;
        rpUsageTitle.value = (group.account_name || '') + ' / ' +
          (group.product_name || productLabel(group.product_code || group.commodity_code)) + ' / ' +
          inst.instance_id;
        // 单位来自资源包组，组的 unit 来自 total_unit/remaining_unit
        rpUsageUnit.value = inst.total_unit || inst.remaining_unit ||
          (group && group.unit) || '';
        rpUsageGranularity.value = 'day';
        rpUsageDays.value = 7;
        rpUsageVisible.value = true;
        loadUsage();
      }
      function closeUsage() {
        rpUsageVisible.value = false;
        rpUsageGroup = null;
      }

      async function loadUsage() {
        if (!rpUsageGroup) return;
        rpUsageLoading.value = true;
        try {
          const params = new URLSearchParams();
          params.append('account_id', rpUsageGroup.account_id || '');
          params.append('instance_id', rpUsageGroup.instance_id || '');
          params.append('product_code', rpUsageGroup.product_code || '');
          params.append('commodity_code', rpUsageGroup.commodity_code || '');
          params.append('package_type', rpUsageGroup.package_type || '');
          params.append('granularity', rpUsageGranularity.value);
          params.append('days', String(rpUsageDays.value));
          const res = await authFetch('/api/resource-packages/usage?' + params.toString());
          const json = await res.json();
          if (json.code === 401) { logout(); return; }
          if (json.code === 0) {
            rpUsageList.value = json.data.list || [];
          } else {
            showToast(json.msg || '用量查询失败', 'error');
          }
        } catch (e) {
          showToast('用量查询失败: ' + e.message, 'error');
        } finally {
          rpUsageLoading.value = false;
        }
      }
      watch([rpUsageGranularity, rpUsageDays], () => {
        if (rpUsageVisible.value) loadUsage();
      });

      const rpChartWidth = 900;
      const rpChartHeight = 240;
      const rpUsageMax = computed(() => Math.max(1, ...rpUsageList.value.map(r => Number(r.used) || 0)));
      const rpUsageChart = computed(() => {
        const rows = rpUsageList.value;
        if (!rows.length) return [];
        const plotW = rpChartWidth - 52;
        const plotH = rpChartHeight - 36;
        const slot = plotW / rows.length;
        const barW = Math.max(2, Math.min(28, slot * 0.6));
        const labelEvery = Math.max(1, Math.ceil(rows.length / 8));
        return rows.map((r, i) => {
          const used = Number(r.used) || 0;
          const h = (used / rpUsageMax.value) * plotH;
          return {
            bucket: r.bucket,
            used: used,
            snapshots: Number(r.snapshots) || 0,
            x: 44 + i * slot + (slot - barW) / 2,
            y: 8 + plotH - h,
            w: barW,
            h: h,
            showLabel: i % labelEvery === 0,
            shortLabel: r.bucket.length > 10 ? r.bucket.slice(5) : r.bucket,
          };
        });
      });

      // 账号下拉的输入筛选：只处理本页的筛选树，不影响其它页面
      function applyNavDirFilter() {
        const drawer = document.querySelector('.cdn-drawer.nav-dir.open');
        if (!drawer) return;
        const kw = navDirKeyword.value.trim().toLowerCase();
        let matched = 0;
        Array.from(drawer.children).forEach(el => {
          if (el.classList.contains('nav-dir-search') ||
              el.classList.contains('cdn-drawer-title') ||
              el.classList.contains('cdn-drawer-group') ||
              el.classList.contains('nav-dir-empty')) {
            el.style.display = '';
            return;
          }
          if (!el.classList.contains('cdn-drawer-item')) return;
          const isTotal = !el.classList.contains('sub-2');
          const text = (el.textContent || '').trim().toLowerCase();
          const show = !kw || isTotal || text.includes(kw);
          el.style.display = show ? '' : 'none';
          if (show && !isTotal) matched++;
        });
        let empty = drawer.querySelector('.nav-dir-empty');
        if (!empty) {
          empty = document.createElement('div');
          empty.className = 'nav-dir-empty';
          empty.textContent = '无匹配账号';
          drawer.appendChild(empty);
        }
        empty.style.display = (kw && matched === 0) ? '' : 'none';
      }
      watch(navDirKeyword, () => nextTick(applyNavDirFilter));

      onMounted(() => { if (CloudCore.checkSessionValid()) fetchResourcePackages(); });

      const navDirLabel = computed(() => {
        const acc = rpAccounts.value.find(a => a.account_id === rpFilters.value.account);
        if (acc) return acc.account_name || acc.account_id;
        return rpFilters.value.account ? '已选账号' : '全部';
      });

      return {
        rpLoading, rpList, rpAccounts, rpErrors, rpLastSyncAt,
        rpFilters, navDirKeyword, navDirLabel, rpExpanded,
        rpUsageVisible, rpUsageLoading, rpUsageTitle, rpUsageGranularity, rpUsageDays, rpUsageList,
        rpUsageUnit, rpHoverBar,
        rpChartWidth, rpChartHeight, rpUsageMax, rpUsageChart,
        filteredResourcePackages, rpSelectAccount, rpStateLabel, rpStateClass, rpTime,
        isExpanded, toggleGroup, rpInstanceStateLabel, rpInstanceStateClass,
        productLabel, formatNum, fetchResourcePackages, openUsage, closeUsage,
        loadUsage, applyNavDirFilter,
      };
    },
  });
})();
