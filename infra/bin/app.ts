#!/usr/bin/env node
import { App } from 'aws-cdk-lib';
import { buildApp } from '../lib/app';
import { parseConfig } from '../lib/config';

const app = new App();
const config = parseConfig((key) => app.node.tryGetContext(key));
buildApp(app, config, process.env.CDK_DEFAULT_ACCOUNT);
