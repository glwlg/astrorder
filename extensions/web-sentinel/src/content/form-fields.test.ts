import { afterEach, describe, expect, it } from 'vitest'
import {
  buildStableFormSelector,
  discoverInteractiveFormFields,
  findDropdownElementByLabel,
  inferDropdownLabel,
  isDropdownRequired,
  selectCustomDropdownOption,
} from './form-fields'

afterEach(() => {
  document.body.innerHTML = ''
})

describe('Web Sentinel Interactive Dropdown Discovery (form-fields)', () => {
  it('discovers Weaver E9 / AntD stacked-label dropdown with required "*" and lazy portal options, then closes popup cleanly', async () => {
    document.body.innerHTML = `
      <div class="wf-field-block">
        <div class="wf-label">影响范围 <span class="help-badge">?</span></div>
        <div class="wf-control-row">
          <div id="field16025" class="wea-select">
            <div class="ant-select">
              <div class="ant-select-selection" role="combobox">
                <div class="ant-select-selection__rendered"></div>
              </div>
            </div>
          </div>
          <span class="req-star" style="color: red">*</span>
        </div>
      </div>
    `

    // Simulate AntD v3 lazy portal appended to document.body when trigger is clicked,
    // and hidden via .ant-select-dropdown-hidden when Escape is pressed.
    let portalEl: HTMLDivElement | null = null
    const trigger = document.querySelector('.ant-select-selection') as HTMLElement
    trigger.addEventListener('click', () => {
      if (!portalEl) {
        portalEl = document.createElement('div')
        portalEl.className = 'ant-select-dropdown'
        portalEl.innerHTML = `
          <ul role="listbox">
            <li role="option" class="ant-select-dropdown-menu-item">&nbsp;</li>
            <li role="option" class="ant-select-dropdown-menu-item">一级</li>
            <li role="option" class="ant-select-dropdown-menu-item">二级</li>
            <li role="option" class="ant-select-dropdown-menu-item">三级</li>
            <li role="option" class="ant-select-dropdown-menu-item">紧急</li>
          </ul>
        `
        document.body.appendChild(portalEl)
      } else {
        portalEl.classList.remove('ant-select-dropdown-hidden')
      }
    })
    document.addEventListener('keydown', (e) => {
      if (e.key === 'Escape' && portalEl) {
        portalEl.classList.add('ant-select-dropdown-hidden')
      }
    })

    const fields = await discoverInteractiveFormFields(document)
    expect(fields).toHaveLength(1)
    expect(fields[0]).toMatchObject({
      key: '影响范围',
      label: '影响范围',
      kind: 'select',
      selector: '#field16025',
      required: true,
      options: ['一级', '二级', '三级', '紧急'],
    })
    expect(fields[0].current_value).toBeUndefined()
    // Popup must be closed after discovery probe
    const finalPortal = portalEl as HTMLDivElement | null
    expect(finalPortal?.classList.contains('ant-select-dropdown-hidden')).toBe(true)

    // Label fallback finds the exact dropdown even if selector shifts
    const byLabel = findDropdownElementByLabel('影响范围', document)
    expect(byLabel?.id).toBe('field16025')
  })

  it('extracts native <select> in 2-col OA table while skipping disabled selects and pagination selects', async () => {
    document.body.innerHTML = `
      <table>
        <tbody>
          <tr>
            <td>风险等级：</td>
            <td>
              <select name="risk_level" required>
                <option value="">请选择</option>
                <option value="low">低风险</option>
                <option value="mid" selected>中风险</option>
                <option value="high">高风险</option>
              </select>
            </td>
          </tr>
          <tr>
            <td>只读状态</td>
            <td>
              <select name="readonly_status" disabled>
                <option value="a">已审批</option>
                <option value="b">草稿</option>
              </select>
            </td>
          </tr>
        </tbody>
      </table>
      <div class="table-footer">
        <label for="page-size-sel">每页</label>
        <select id="page-size-sel">
          <option value="10">10 条/页</option>
          <option value="20">20 条/页</option>
          <option value="50">50 条/页</option>
        </select>
      </div>
      <div class="ant-pagination">
        <select aria-label="分页大小">
          <option>10 / page</option>
          <option>20 / page</option>
        </select>
      </div>
    `

    const fields = await discoverInteractiveFormFields(document)
    expect(fields).toHaveLength(1)
    expect(fields[0]).toEqual({
      key: '风险等级',
      label: '风险等级',
      kind: 'select',
      selector: 'select[name="risk_level"]',
      options: ['低风险', '中风险', '高风险'],
      current_value: '中风险',
      required: true,
    })

    const selEl = document.querySelector('select[name="risk_level"]')!
    expect(inferDropdownLabel(selEl)).toBe('风险等级')
    expect(isDropdownRequired(selEl)).toBe(true)
    expect(buildStableFormSelector(selEl)).toBe('select[name="risk_level"]')
  })

  it('ignores hidden prior AntD portals when probing a second custom dropdown', async () => {
    document.body.innerHTML = `
      <div class="ant-select-dropdown ant-select-dropdown-hidden">
        <ul>
          <li role="option" class="ant-select-dropdown-menu-item">陈旧选项A</li>
          <li role="option" class="ant-select-dropdown-menu-item">陈旧选项B</li>
        </ul>
      </div>
      <div class="ant-form-item">
        <div class="ant-form-item-label"><label>变更类型</label></div>
        <div class="ant-select" data-fieldmark="change_type">
          <div class="ant-select-selector" role="combobox">
            <span class="ant-select-selection-item">常规变更</span>
          </div>
        </div>
      </div>
    `

    const trigger = document.querySelector('.ant-select-selector') as HTMLElement
    trigger.addEventListener('click', () => {
      const popup = document.createElement('div')
      popup.className = 'ant-select-dropdown fresh-popup'
      popup.innerHTML = `
        <div role="option" class="ant-select-item-option">常规变更</div>
        <div role="option" class="ant-select-item-option">紧急变更</div>
      `
      document.body.appendChild(popup)
    })

    const fields = await discoverInteractiveFormFields(document)
    expect(fields).toHaveLength(1)
    expect(fields[0]).toEqual({
      key: '变更类型',
      label: '变更类型',
      kind: 'select',
      selector: '[data-fieldmark="change_type"]',
      options: ['常规变更', '紧急变更'],
      current_value: '常规变更',
    })
  })

  it('extracts options in <100ms even when AntD enter animation is frozen at opacity:0 in a background tab, skips wea-browser & CKEditor, and handles Weaver Excel colSpan + spacer rows', async () => {
    document.body.innerHTML = `
      <div class="cke">
        <div class="cke_top">
          <div class="ant-select" aria-label="字体"><div class="ant-select-selection" role="combobox"></div></div>
        </div>
      </div>
      <table class="excelMainTable">
        <tbody>
          <tr>
            <td>发起人</td>
            <td>
              <div class="wea-browser">
                <div class="ant-select ant-select-combobox">
                  <div class="ant-select-selection" role="combobox"></div>
                </div>
              </div>
            </td>
          </tr>
          <tr>
            <td colspan="2">
              影响范围
              <span class="help-badge">?</span>
              <span class="wf-tip-content" style="display:none">这是一段超过二十八个字符的隐藏帮助提示说明不应该干扰字段标题识别</span>
            </td>
          </tr>
          <tr class="spacer-row"><td colspan="2"></td></tr>
          <tr>
            <td colspan="2">
              <div id="field16025" class="wea-select">
                <div class="ant-select ant-select-enabled">
                  <div class="ant-select-selection ant-select-selection--single" role="combobox">
                    <div class="ant-select-selection__rendered"></div>
                  </div>
                </div>
              </div>
              <span class="wea-required-icon">*</span>
            </td>
          </tr>
        </tbody>
      </table>
    `

    const browserTrigger = document.querySelector('.wea-browser .ant-select-selection') as HTMLElement
    let browserClicked = 0
    browserTrigger.addEventListener('mousedown', () => browserClicked++)
    browserTrigger.addEventListener('click', () => browserClicked++)

    // Simulate AntD v3 background-tab frozen CSS animation (opacity: 0 while display: block)
    const selectTrigger = document.querySelector('#field16025 .ant-select-selection') as HTMLElement
    let popupEl: HTMLDivElement | null = null
    selectTrigger.addEventListener('click', () => {
      if (!popupEl) {
        popupEl = document.createElement('div')
        popupEl.className = 'ant-select-dropdown slide-up-enter'
        popupEl.style.display = 'block'
        popupEl.style.opacity = '0'
        popupEl.innerHTML = `
          <div id="rc-select-listbox-1">
            <ul role="listbox" class="ant-select-dropdown-menu">
              <li role="option" class="ant-select-dropdown-menu-item">&nbsp;</li>
              <li role="option" class="ant-select-dropdown-menu-item">一级</li>
              <li role="option" class="ant-select-dropdown-menu-item">二级</li>
              <li role="option" class="ant-select-dropdown-menu-item">三级</li>
              <li role="option" class="ant-select-dropdown-menu-item">紧急</li>
            </ul>
          </div>
        `
        document.body.appendChild(popupEl)
        selectTrigger.setAttribute('aria-controls', 'rc-select-listbox-1')
      }
    })
    document.addEventListener('keydown', (e) => {
      if (e.key === 'Escape' && popupEl) {
        popupEl.classList.add('ant-select-dropdown-hidden')
      }
    })

    const t0 = Date.now()
    const fields = await discoverInteractiveFormFields(document)
    const elapsed = Date.now() - t0

    expect(browserClicked).toBe(0)
    expect(elapsed).toBeLessThan(150)
    expect(fields).toHaveLength(1)
    expect(fields[0]).toEqual({
      key: '影响范围',
      label: '影响范围',
      kind: 'select',
      selector: '#field16025',
      options: ['一级', '二级', '三级', '紧急'],
      required: true,
    })
    const finalPopup = popupEl as HTMLDivElement | null
    expect(finalPopup?.classList.contains('ant-select-dropdown-hidden')).toBe(true)
  })

  it('does not double-toggle AntD v4/v5 dropdowns that open on mousedown', async () => {
    document.body.innerHTML = `
      <div class="ant-form-item">
        <div class="ant-form-item-label"><label>紧急程度</label></div>
        <div class="ant-select" data-fieldmark="urgency">
          <div class="ant-select-selector" role="combobox"></div>
        </div>
      </div>
    `
    const trigger = document.querySelector('.ant-select-selector') as HTMLElement
    let isOpen = false
    let popup: HTMLDivElement | null = null
    const toggle = () => {
      isOpen = !isOpen
      if (isOpen) {
        if (!popup) {
          popup = document.createElement('div')
          popup.className = 'ant-select-dropdown'
          popup.innerHTML = `
            <div role="option" class="ant-select-item-option">普通</div>
            <div role="option" class="ant-select-item-option">加急</div>
          `
          document.body.appendChild(popup)
        }
        popup.classList.remove('ant-select-dropdown-hidden')
      } else if (popup) {
        popup.classList.add('ant-select-dropdown-hidden')
      }
    }
    trigger.addEventListener('mousedown', toggle)
    trigger.addEventListener('click', toggle)

    const fields = await discoverInteractiveFormFields(document)
    expect(fields).toHaveLength(1)
    expect(fields[0].options).toEqual(['普通', '加急'])
  })
})

describe('Complex Dropdown / Custom Popover Selection (selectCustomDropdownOption)', () => {
  it('selects custom account popover option without double-toggle close and ignores background table text', async () => {
    document.body.innerHTML = `
      <header class="top-bar">
        <div class="account-info_wrapper__abc" style="cursor: pointer">
          <img class="account-info_icon__1" src="avatar.png" />
          <span class="account-info_name__def">Alpha Team</span>
        </div>
      </header>
      <main>
        <table>
          <tbody>
            <tr><td>ITEM-1001</td><td class="bg-cell">Beta Team</td></tr>
          </tbody>
        </table>
      </main>
    `

    const wrapper = document.querySelector('.account-info_wrapper__abc') as HTMLElement
    const img = document.querySelector('img.account-info_icon__1') as HTMLElement
    const bgCell = document.querySelector('.bg-cell') as HTMLElement

    let bgCellClicks = 0
    bgCell.addEventListener('click', () => {
      bgCellClicks++
    })

    let triggerClicks = 0
    let switchedTo = ''
    let portal: HTMLDivElement | null = null

    wrapper.addEventListener('click', () => {
      triggerClicks++
      if (portal) {
        // Second click toggles popover CLOSED
        portal.remove()
        portal = null
        return
      }
      portal = document.createElement('div')
      portal.className = 'account-popover_panel__xyz'
      portal.style.position = 'fixed'
      portal.style.zIndex = '1050'
      portal.innerHTML = `
        <div class="account-popover_header__1">Alpha Team <span>标准版</span></div>
        <div class="account-popover_section__2">切换账号</div>
        <div class="account-popover_list__3">
          <div class="account-card" style="cursor: pointer" data-account="Alpha Team">
            <span>Alpha Team</span><span class="badge">当前登录</span>
          </div>
          <div class="account-card" style="cursor: pointer" data-account="Beta Team">
            <span>Beta Team</span>
          </div>
          <div class="account-card" style="cursor: pointer" data-account="Gamma Team">
            <span>Gamma Team</span>
          </div>
        </div>
      `
      portal.querySelectorAll('.account-card').forEach((card) => {
        card.addEventListener('click', () => {
          switchedTo = card.getAttribute('data-account') || ''
        })
      })
      document.body.appendChild(portal)
    })

    // 1. Selecting already-active option short-circuits cleanly without toggling popover
    const sameRes = await selectCustomDropdownOption(img, 'Alpha Team', { timeoutMs: 400 })
    expect(sameRes.ok).toBe(true)
    expect(sameRes.detail).toContain('无需切换')
    expect(triggerClicks).toBe(0)

    // 2. Selecting another option opens popover ONCE, ignores background table cell, clicks popover card
    const res = await selectCustomDropdownOption(img, 'Beta Team', { timeoutMs: 600 })
    expect(res.ok).toBe(true)
    expect(triggerClicks).toBe(1)
    expect(bgCellClicks).toBe(0)
    expect(switchedTo).toBe('Beta Team')
  })

  it('supports hover-triggered custom dropdown popovers when click does not open anything', async () => {
    document.body.innerHTML = `
      <div class="region-hover-trigger" style="cursor: pointer">
        <span>区域：区域B</span>
      </div>
    `
    const trigger = document.querySelector('.region-hover-trigger') as HTMLElement
    let chosen = ''
    trigger.addEventListener('mouseenter', () => {
      if (document.querySelector('.hover-menu')) return
      const menu = document.createElement('div')
      menu.className = 'hover-menu popover-layer'
      menu.style.position = 'absolute'
      menu.innerHTML = `
        <div class="region-item" style="cursor: pointer">全部</div>
        <div class="region-item" style="cursor: pointer">区域A</div>
      `
      menu.querySelectorAll('.region-item').forEach((it) => {
        it.addEventListener('click', () => {
          chosen = (it.textContent || '').trim()
        })
      })
      document.body.appendChild(menu)
    })

    const res = await selectCustomDropdownOption(trigger, '区域A', { timeoutMs: 400 })
    expect(res.ok).toBe(true)
    expect(chosen).toBe('区域A')
  })

  it('does not let mousedown ripple inside trigger suppress the click that opens a popover', async () => {
    document.body.innerHTML = `
      <button class="custom-trigger"><span>分组 A</span></button>
    `
    const btn = document.querySelector('.custom-trigger') as HTMLElement
    btn.addEventListener('mousedown', () => {
      const ripple = document.createElement('span')
      ripple.className = 'ripple-wave'
      btn.appendChild(ripple)
    })
    let picked = ''
    btn.addEventListener('click', () => {
      const pop = document.createElement('div')
      pop.className = 'custom-popover'
      pop.style.position = 'fixed'
      pop.innerHTML = `<div class="opt" style="cursor: pointer">分组 B</div>`
      pop.querySelector('.opt')!.addEventListener('click', () => {
        picked = '分组 B'
      })
      document.body.appendChild(pop)
    })

    const res = await selectCustomDropdownOption(btn, '分组 B', { timeoutMs: 400 })
    expect(res.ok).toBe(true)
    expect(picked).toBe('分组 B')
  })

  it('auto-filters searchable complex popover when target option only renders after searching', async () => {
    document.body.innerHTML = `
      <div class="node-picker" style="cursor: pointer">选择节点</div>
    `
    const trigger = document.querySelector('.node-picker') as HTMLElement
    const allNodes = ['节点一号', '节点二号', '节点三号', '节点四号']
    let picked = ''

    trigger.addEventListener('click', () => {
      if (document.querySelector('.node-popover')) return
      const pop = document.createElement('div')
      pop.className = 'node-popover dropdown-panel'
      pop.style.position = 'fixed'
      pop.innerHTML = `
        <input class="node-search" type="text" placeholder="搜索节点" />
        <div class="node-list"></div>
      `
      const list = pop.querySelector('.node-list') as HTMLElement
      const renderItems = (items: string[]) => {
        list.innerHTML = items.map((n) => `<div class="node-row" style="cursor:pointer">${n}</div>`).join('')
        list.querySelectorAll('.node-row').forEach((row) => {
          row.addEventListener('click', () => {
            picked = (row.textContent || '').trim()
          })
        })
      }
      // Initially only top 2 items rendered (virtualized/truncated)
      renderItems(allNodes.slice(0, 2))
      const inp = pop.querySelector('.node-search') as HTMLInputElement
      inp.addEventListener('input', () => {
        const q = inp.value.trim()
        renderItems(allNodes.filter((w) => w.includes(q)))
      })
      document.body.appendChild(pop)
    })

    const res = await selectCustomDropdownOption(trigger, '节点四号', {
      timeoutMs: 400,
      setInputValue: (el, val) => {
        const inp = el as HTMLInputElement
        inp.value = val
        inp.dispatchEvent(new Event('input', { bubbles: true }))
        return true
      },
    })
    expect(res.ok).toBe(true)
    expect(picked).toBe('节点四号')
  })

  it('matches badge-suffixed options like "Alpha Team 当前登录" inside pre-mounted hidden popover', async () => {
    document.body.innerHTML = `
      <div class="switcher" style="cursor: pointer">切换分组</div>
      <div class="switcher-popover" style="display: none; position: fixed">
        <div class="item" style="cursor: pointer">Alpha Team 当前登录</div>
        <div class="item" style="cursor: pointer">Beta Team</div>
      </div>
    `
    const switcher = document.querySelector('.switcher') as HTMLElement
    const pop = document.querySelector('.switcher-popover') as HTMLElement
    let clickedText = ''
    switcher.addEventListener('click', () => {
      pop.style.display = pop.style.display === 'none' ? 'block' : 'none'
    })
    pop.querySelectorAll('.item').forEach((item) => {
      item.addEventListener('click', () => {
        clickedText = (item.textContent || '').trim()
      })
    })

    const res = await selectCustomDropdownOption(switcher, 'Alpha Team', { timeoutMs: 400 })
    expect(res.ok).toBe(true)
    expect(clickedText).toBe('Alpha Team 当前登录')
  })

  it('stays fast on large DOM pages with rapid MutationObserver bursts by coalescing and scoping to fresh overlays', async () => {
    const bulkRows = Array.from({ length: 800 }, (_, i) => `<div class="erp-row"><span>订单行 #${i}</span></div>`).join('')
    document.body.innerHTML = `
      <div class="erp-shell">${bulkRows}</div>
      <div class="shop-switcher" style="cursor: pointer">当前：一店</div>
    `
    const switcher = document.querySelector('.shop-switcher') as HTMLElement
    let picked = ''

    switcher.addEventListener('click', () => {
      // Simulate heavy React/Vue background noise mutations followed by the real popover
      const shell = document.querySelector('.erp-shell')!
      for (let i = 0; i < 30; i++) {
        const badge = document.createElement('span')
        badge.textContent = `状态更新 ${i}`
        shell.appendChild(badge)
      }
      const pop = document.createElement('div')
      pop.className = 'shop-popover dropdown-panel'
      pop.style.position = 'fixed'
      pop.innerHTML = `
        <div class="shop-opt" style="cursor: pointer">一店</div>
        <div class="shop-opt" style="cursor: pointer">旗舰二店</div>
      `
      pop.querySelectorAll('.shop-opt').forEach((opt) => {
        opt.addEventListener('click', () => {
          picked = (opt.textContent || '').trim()
        })
      })
      document.body.appendChild(pop)
    })

    const t0 = Date.now()
    const res = await selectCustomDropdownOption(switcher, '旗舰二店', { timeoutMs: 400 })
    const elapsed = Date.now() - t0
    expect(res.ok).toBe(true)
    expect(picked).toBe('旗舰二店')
    expect(elapsed).toBeLessThan(350)
  })

  it('scrolls virtualized popover options in hidden/background tabs without stalling on setTimeout clamping', async () => {
    document.body.innerHTML = `<div class="virt-trigger" style="cursor: pointer">选择仓库</div>`
    const trigger = document.querySelector('.virt-trigger') as HTMLElement
    const hiddenDesc = Object.getOwnPropertyDescriptor(document, 'hidden')
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => true })

    let picked = ''
    try {
      trigger.addEventListener('click', () => {
        const pop = document.createElement('div')
        pop.className = 'virt-popover dropdown-panel'
        pop.style.position = 'fixed'
        const list = document.createElement('div')
        list.className = 'virt-list'
        Object.defineProperty(list, 'clientHeight', { configurable: true, value: 160 })
        Object.defineProperty(list, 'scrollHeight', { configurable: true, value: 640 })
        list.innerHTML = `<div class="virt-opt" style="cursor:pointer">仓库 1</div>`
        list.addEventListener('scroll', () => {
          if (list.scrollTop > 0) {
            list.innerHTML = `<div class="virt-opt" style="cursor:pointer">华南总仓</div>`
            list.querySelector('.virt-opt')!.addEventListener('click', () => {
              picked = '华南总仓'
            })
          }
        })
        pop.appendChild(list)
        document.body.appendChild(pop)
      })

      const t0 = Date.now()
      const res = await selectCustomDropdownOption(trigger, '华南总仓', { timeoutMs: 300 })
      const elapsed = Date.now() - t0
      expect(res.ok).toBe(true)
      expect(picked).toBe('华南总仓')
      expect(elapsed).toBeLessThan(500)
    } finally {
      if (hiddenDesc) {
        Object.defineProperty(document, 'hidden', hiddenDesc)
      } else {
        Object.defineProperty(document, 'hidden', { configurable: true, get: () => false })
      }
    }
  })
})
