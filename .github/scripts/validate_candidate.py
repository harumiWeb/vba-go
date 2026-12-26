"""Validate opt-in public candidate identity before any candidate code executes."""
import json
import os
import re
import urllib.parse
import urllib.request

REPO = 'harumiWeb/vba-go'
REPO_ID = 1503151648


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None


def get_json(path):
    opener = urllib.request.build_opener(NoRedirect())
    req = urllib.request.Request('https://api.github.com/repos/' + REPO + path,
                                 headers={'Accept': 'application/vnd.github+json',
                                          'X-GitHub-Api-Version': '2022-11-28',
                                          'User-Agent': 'vba-go-candidate-ci'})
    with opener.open(req, timeout=30) as response:
        return json.load(response)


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
