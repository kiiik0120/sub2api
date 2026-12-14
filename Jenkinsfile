pipeline {
    agent any
    options {
        skipDefaultCheckout(true)
        disableConcurrentBuilds()
        timeout(time: 60, unit: 'MINUTES')
        buildDiscarder(logRotator(numToKeepStr: '30'))
    }
    triggers { pollSCM('H/5 * * * *') }
    stages {
        stage('Checkout main') {
            steps {
                retry(3) { checkout scm }
                sh '''
                    set -eu
                    test "$(git rev-parse HEAD)" = "$(git rev-parse refs/remotes/origin/main)"
                    git diff --quiet HEAD --
                '''
                script {
                    env.REVISION = sh(script: 'git rev-parse HEAD', returnStdout: true).trim()
                    env.IMAGE_TAG = sh(script: 'printf "%.9s-%s" "$REVISION" "$(TZ=Asia/Shanghai date +%Y%m%d%H%M%S)"', returnStdout: true).trim()
                    currentBuild.displayName = "#${env.BUILD_NUMBER} ${env.IMAGE_TAG}"
                }
            }
        }
        stage('Build and smoke test') {
            steps {
                retry(2) { sh 'bash deploy/jenkins/image.sh build' }
            }
        }
        stage('Publish to Harbor') {
            steps {
                withCredentials([usernamePassword(credentialsId: 'harbor-robot-creds',
                    usernameVariable: 'HARBOR_USER', passwordVariable: 'HARBOR_PASSWORD')]) {
                    sh 'bash deploy/jenkins/image.sh publish'
                }
                archiveArtifacts artifacts: 'image.txt', fingerprint: true
                script { currentBuild.description = readFile('image.txt').readLines()[0] }
            }
        }
    }
    post {
        always {
            sh 'if [ -n "${IMAGE_TAG:-}" ] && [ -f deploy/jenkins/image.sh ]; then bash deploy/jenkins/image.sh cleanup; fi'
        }
    }
}
