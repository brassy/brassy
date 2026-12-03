export default {
  extends: ['@commitlint/config-conventional'],
  rules: {
    'scope-enum': [
      2,
      'always',
      [
        'config', 'scanner', 'library', 'store', 'stream', 'transcode', 'artwork', 'playback',
        'devices', 'server', 'upnp', 'slimproto', 'linkplay', 'subsonic', 'api', 'events', 'web', 'deps', 'release',
        'docs', 'protocols', 'ci', 'auth', 'desktop',
      ],
    ],
    'body-max-line-length': [0],
  },
};
