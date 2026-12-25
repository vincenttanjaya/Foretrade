import { afterEach, describe, expect, it, vi } from 'vitest'
import * as fx from '../test/fixtures'
import { fakePush, IPHONE } from '../test/push'
import { ApiError } from './api'
import { deviceName, enablePush, leaveDevice, pushApi, pushSupport, removeDevice, syncDevice, thisDevice } from './push'

const KEY = fx.notificationChannels().push.publicKey!
const channels = fx.notificationChannels()
const reply = (id = 'd-1') => vi.spyOn(pushApi, 'subscribe').mockResolvedValue({ id, channels })
const removed = () => vi.spyOn(pushApi, 'removeDevice').mockResolvedValue({ channels })
afterEach(() => localStorage.clear())

describe('push on this device', () => {
  it('says what stands in the way', () => {
    fakePush()
    expect(pushSupport()).toBe('ok')
    fakePush({ secure: false, ua: IPHONE })
    expect(pushSupport()).toBe('insecure')
    fakePush({ ua: IPHONE })
    expect(pushSupport()).toBe('install')
    fakePush({ ua: IPHONE, standalone: true })
    expect(pushSupport()).toBe('ok')
    fakePush({ permission: 'denied' })
    expect(pushSupport()).toBe('denied')
    vi.stubGlobal('navigator', { userAgent: 'x', maxTouchPoints: 0 })
    expect(pushSupport()).toBe('unsupported')
  })

  it('names the device as its owner would', () => {
    fakePush()
    expect(deviceName('Mozilla/5.0 (Linux; Android 16) Chrome/140.0 Mobile Safari/537.36')).toBe('Android, Chrome')
    expect(deviceName('Mozilla/5.0 (Windows NT 10.0) Chrome/140.0 Safari/537.36 Edg/140.0')).toBe('Windows, Edge')
    expect(deviceName('Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Version/18.5 Safari/605.1.15')).toBe('Mac, Safari')
    expect(deviceName('Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Firefox/140.0')).toBe('Linux, Firefox')
    fakePush({ ua: IPHONE })
    expect(deviceName()).toBe('iPhone, Safari')
  })

  it('subscribes under the server key and remembers which device it is', async () => {
    const b = fakePush()
    const post = reply()
    await expect(enablePush(KEY, 'u1')).resolves.toBe(channels)
    expect(b.serviceWorker.register).toHaveBeenCalledWith(expect.stringMatching(/^\/sw\.js/), { updateViaCache: 'none' })
    const options = (b.pushManager.subscribe.mock.calls as unknown as [{ applicationServerKey: Uint8Array; userVisibleOnly: boolean }][])[0][0]
    expect(options.userVisibleOnly).toBe(true)
    expect(options.applicationServerKey).toHaveLength(65)
    expect(options.applicationServerKey[0]).toBe(4)
    expect(post).toHaveBeenCalledWith({ endpoint: b.state.endpoint, p256dh: 'P', auth: 'A', publicKey: KEY, name: 'Windows, Chrome' })
    expect(thisDevice()).toBe('d-1')
  })

  it('subscribes afresh when the browser still holds an old server key', async () => {
    const b = fakePush()
    b.state.endpoint = 'https://fcm.googleapis.com/fcm/send/old'
    b.pushManager.subscribe.mockRejectedValueOnce(new DOMException('different applicationServerKey', 'InvalidStateError'))
    const post = reply()
    await enablePush(KEY, 'u1')
    expect(post.mock.calls[0][0].endpoint).toBe('https://fcm.googleapis.com/fcm/send/1')
  })

  it('asks nothing of the server when the user says no', async () => {
    fakePush({ answer: 'denied' })
    const post = reply()
    await expect(enablePush(KEY, 'u1')).rejects.toThrow('blocked for this site')
    fakePush({ answer: 'default' })
    await expect(enablePush(KEY, 'u1')).rejects.toThrow('choose Allow')
    expect(post).not.toHaveBeenCalled()
    expect(thisDevice()).toBeNull()
  })

  it('reports a new address under the old one, once', async () => {
    const b = fakePush({ permission: 'granted' })
    const post = reply()
    await enablePush(KEY, 'u1')
    const old = b.state.endpoint
    await syncDevice('u1')
    expect(post).toHaveBeenCalledTimes(1) // nothing changed
    b.state.endpoint = 'https://fcm.googleapis.com/fcm/send/new'
    await syncDevice('u1')
    expect(post).toHaveBeenLastCalledWith({ endpoint: b.state.endpoint, p256dh: 'P', auth: 'A', publicKey: KEY, replaces: old })
    await syncDevice('u1')
    expect(post).toHaveBeenCalledTimes(2)
  })

  it('stays off when it was removed from another device', async () => {
    const b = fakePush({ permission: 'granted' })
    const post = reply()
    await enablePush(KEY, 'u1')
    b.state.endpoint = 'https://fcm.googleapis.com/fcm/send/new'
    post.mockRejectedValue(new ApiError(404, 'not_found', 'not found'))
    await syncDevice('u1')
    expect(thisDevice()).toBeNull()
    expect(b.state.endpoint).toBeNull()
  })

  it('keeps the subscription through a server that is down', async () => {
    const b = fakePush({ permission: 'granted' })
    const post = reply()
    await enablePush(KEY, 'u1')
    b.state.endpoint = 'https://fcm.googleapis.com/fcm/send/new'
    post.mockRejectedValue(new ApiError(0, 'network', 'offline'))
    await syncDevice('u1')
    expect(thisDevice()).toBe('d-1')
    expect(b.state.endpoint).not.toBeNull()
  })

  it("never leaves one person's notifications to the next: another account, or signing out", async () => {
    const b = fakePush({ permission: 'granted' })
    reply()
    const del = removed()
    await enablePush(KEY, 'u1')
    await syncDevice('u2')
    expect(b.state.endpoint).toBeNull()
    expect(thisDevice()).toBeNull()

    await enablePush(KEY, 'u2')
    del.mockRejectedValue(new ApiError(0, 'network', 'offline'))
    await leaveDevice()
    expect(del).toHaveBeenCalledWith('d-1')
    expect(b.state.endpoint).toBeNull() // even when the server can't be told
    del.mockClear()
    await leaveDevice()
    expect(del).not.toHaveBeenCalled()
  })

  it('lets go of its own subscription only when it is the one removed', async () => {
    const b = fakePush()
    reply()
    removed()
    await enablePush(KEY, 'u1')
    await removeDevice('d-2')
    expect(b.state.endpoint).not.toBeNull()
    await removeDevice('d-1')
    expect(b.state.endpoint).toBeNull()
  })

  it('leaves a browser that never subscribed alone', async () => {
    const b = fakePush()
    await syncDevice('u1')
    expect(b.serviceWorker.register).not.toHaveBeenCalled()
    fakePush({ ua: IPHONE, standalone: true })
    await syncDevice('u1') // installed: the worker brings the offline page
    expect(navigator.serviceWorker.register).toHaveBeenCalled()
  })
})
