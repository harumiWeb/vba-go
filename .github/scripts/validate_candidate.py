"""Validate opt-in public candidate identity before any candidate code executes."""
import json
import os
import re
import urllib.error
import urllib.parse
import urllib.request

REPO = 'harumiWeb/vba-go'
REPO_ID = 1503151648


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None

    def http_error_302(self, *args, **kwargs):
        # Use urllib's default HTTP error without parsing Location or URI.
        return None

    http_error_301 = http_error_303 = http_error_307 = http_error_308 = http_error_302


def http_failure(error):
    details = {'status': error.code}
    for field, header in (
        ('rate_limit_limit', 'X-RateLimit-Limit'),
        ('rate_limit_remaining', 'X-RateLimit-Remaining'),
        ('rate_limit_reset', 'X-RateLimit-Reset'),
    ):
        values = error.headers.get_all(header, [])
        if len(values) == 1 and re.fullmatch(r'[0-9]{1,12}', values[0]):
            details[field] = int(values[0])
    request_ids = error.headers.get_all('X-GitHub-Request-Id', [])
    if len(request_ids) == 1 and re.fullmatch(r'[0-9A-Fa-f]{1,16}(?::[0-9A-Fa-f]{1,16}){2,5}', request_ids[0]):
        details['request_id'] = request_ids[0]
    if error.headers.get_all('X-RateLimit-Resource', []) == ['core']:
        details['rate_limit_resource'] = 'core'
    return 'GitHub API request failed: ' + json.dumps(details, sort_keys=True)


def get_json(path):
    token = os.environ.get('CANDIDATE_API_TOKEN', '')
    if not token:
        raise SystemExit('Missing GitHub Actions candidate API token')
    request = urllib.request.Request('https://api.github.com/repos/' + REPO + path,
                                     headers={'Accept': 'application/vnd.github+json',
                                              'X-GitHub-Api-Version': '2022-11-28',
                                              'User-Agent': 'vba-go-candidate-ci'})
    request.add_unredirected_header('Authorization', 'Bearer ' + token)
    opener = urllib.request.build_opener(NoRedirect())
    try:
        with opener.open(request, timeout=30) as response:
            return json.load(response)
    except urllib.error.HTTPError as error:
        raise SystemExit(http_failure(error)) from None
    except Exception:
        # Transport and decoding exceptions can contain untrusted response text.
        raise SystemExit('GitHub API request failed') from None


def validate(values, get=get_json):
    if (values.get('GITHUB_EVENT_NAME') != 'workflow_dispatch'
            or values.get('GITHUB_REPOSITORY') != REPO
            or values.get('GITHUB_REPOSITORY_ID') != str(REPO_ID)):
        raise ValueError('Candidate dispatch must originate in the canonical public repository')
    branch = values.get('CANDIDATE_BRANCH', '')
    sha = values.get('CANDIDATE_SHA', '')
    tree = values.get('CANDIDATE_TREE', '')
    nonce = values.get('REQUEST_ID', '')
    if not re.fullmatch(r'[A-Za-z0-9_-]{16,64}', nonce):
        raise ValueError('request_id must be 16-64 ASCII letters, digits, underscores or hyphens')
    if not all(re.fullmatch(r'[0-9a-f]{40}', x) for x in (sha, tree)):
        raise ValueError('candidate_sha and candidate_tree must be full lowercase 40-hex identifiers')
    # Intentionally conservative branch subset; no tags, symbolic refs or main.
    if (not re.fullmatch(r'[A-Za-z0-9_-]+(?:/[A-Za-z0-9_-]+)*', branch)
            or branch == 'main' or branch.startswith('refs/')):
        raise ValueError('candidate_branch must be a public feature branch name in the allowed subset')
    repo = get('')
    if repo.get('id') != REPO_ID or repo.get('full_name') != REPO or repo.get('private') is not False:
        raise ValueError('Repository identity or visibility mismatch')
    remote = get('/branches/' + urllib.parse.quote(branch, safe=''))
    if remote.get('name') != branch or remote.get('commit', {}).get('sha') != sha:
        raise ValueError('Candidate branch moved or expected head does not match')
    commit = get('/git/commits/' + sha)
    if commit.get('sha') != sha or commit.get('tree', {}).get('sha') != tree:
        raise ValueError('Candidate commit/tree mismatch')
    return sha, tree


if __name__ == '__main__':
    sha, tree = validate(os.environ)
    with open(os.environ['GITHUB_OUTPUT'], 'a', encoding='utf-8') as output:
        output.write('sha=' + sha + '\ntree=' + tree + '\n')
    record = {key: os.environ.get(key, '') for key in
              ('GITHUB_REPOSITORY', 'GITHUB_SHA', 'GITHUB_WORKFLOW_REF',
               'GITHUB_WORKFLOW_SHA', 'CANDIDATE_BRANCH', 'REQUEST_ID')}
    record.update(candidate_sha=sha, candidate_tree=tree)
    print(json.dumps(record, sort_keys=True))
    with open(os.environ['GITHUB_STEP_SUMMARY'], 'a', encoding='utf-8') as summary:
        summary.write('### Validated candidate identity\n```json\n' +
                      json.dumps(record, sort_keys=True, indent=2) + '\n```\n')
